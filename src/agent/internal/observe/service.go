package observe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const regularInterval = 5 * time.Second

// Only fixed codes can reach history or exports. Raw errors may contain
// addresses, credentials or paths.
var (
	ErrUnverified     = errors.New("engine not verified")
	ErrEngineStopped  = errors.New("engine stopped")
	ErrReadRejected   = errors.New("observation rejected")
	ErrInvalidReading = errors.New("invalid observation")
)

func gapReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "source_timeout"
	case errors.Is(err, ErrEngineStopped):
		return "engine_stopped"
	case errors.Is(err, ErrUnverified):
		return "engine_unverified"
	case errors.Is(err, ErrReadRejected):
		return "source_rejected"
	case errors.Is(err, ErrInvalidReading):
		return "source_incomplete"
	default:
		return "source_unavailable"
	}
}

type Source struct {
	Read      func(context.Context) (Reading, error)
	Events    func(context.Context, int) ([]EngineEvent, error)
	EnginePID int
}

type EngineEvent struct {
	ID     int
	At     time.Time
	Device string
	Opened bool
}

type Series struct {
	minute time.Time
	totals map[Path]Record
}

type Service struct {
	disk   store
	writer sync.Mutex // Serialize draining pending events and appending them to disk.
	mu     sync.Mutex
	view   Status
	// The agent loop schedules the only sampler. Commands can enqueue typed
	// diagnostic events while the sampler is reading or writing.
	active      atomic.Bool
	worker      sync.WaitGroup
	next        time.Time
	tracker     Tracker
	series      Series
	resources   resourceHistory
	gap         string
	pending     []Record
	dropped     bool
	lastPrune   time.Time
	lastUsage   time.Time
	eventID     int
	eventEngine time.Time
}

func New(root string, disabled bool) *Service {
	limits := make(map[string]RetentionLimit, len(retentionByMode))
	for mode, limit := range retentionByMode {
		limits[mode] = RetentionLimit{Days: int(limit.age.Hours()) / 24, Bytes: limit.bytes}
	}
	return &Service{disk: store{root: filepath.Join(root, "network-observation")}, view: Status{Disabled: disabled, Paths: []Path{}, Retention: limits}}
}

func (s *Service) Status(now time.Time) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	return s.view // Published slices and Session values are immutable.
}

func (s *Service) Start(now time.Time, device string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	if s.view.Disabled {
		return s.view, errors.New("此运行实例已关闭网络采集。")
	}
	if s.view.Session != nil {
		return s.view, errors.New("已有诊断会话，请先结束当前会话。")
	}
	s.view.Session = &Session{Device: device, Started: now.UnixMilli(), Expires: now.Add(15 * time.Minute).UnixMilli()}
	s.enqueue(Record{At: now.UnixMilli(), Kind: "diagnostic_started", Device: device})
	s.next = time.Time{}
	return s.view, nil
}

func (s *Service) Stop(now time.Time) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	s.finish(now, "manual")
	s.next = time.Time{}
	return s.view
}

func (s *Service) expire(now time.Time) {
	if session := s.view.Session; session != nil && now.UnixMilli() >= session.Expires {
		s.finish(time.UnixMilli(session.Expires), "expired")
	}
}

func (s *Service) finish(now time.Time, reason string) {
	if session := s.view.Session; session != nil {
		s.enqueue(Record{At: now.UnixMilli(), Kind: "diagnostic_ended", Device: session.Device, Reason: reason})
		s.view.Session = nil
		s.view.LastEnd = &SessionEnd{At: now.UnixMilli(), Reason: reason}
	}
}

func (s *Service) enqueue(item Record) {
	if len(s.pending) == 256 {
		s.dropped = true
		return
	}
	s.pending = append(s.pending, item)
}

func (s *Service) Route(now time.Time, device, target string, complete, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	if s.view.Session == nil || s.view.Session.Device != device {
		return
	}
	if target != "native" && target != "tailnet" {
		target = "unknown"
	}
	kind := "route_requested"
	if failed {
		kind = "route_failed"
	} else if complete {
		kind = "route_applied"
	}
	s.enqueue(Record{At: now.UnixMilli(), Kind: kind, Device: device, Channel: target})
}

// ConnectionAction stores only fixed action codes. No endpoint or error text is persisted.
func (s *Service) ConnectionAction(device, action, channel string, failed bool) {
	if s == nil || s.view.Disabled {
		return
	}
	if channel != "native" && channel != "tailnet" {
		channel = ""
	}
	kind := "probe_completed"
	if failed {
		kind = "probe_failed"
	}
	if action == "device_connect" {
		kind = "connect_requested"
		if failed {
			kind = "connect_failed"
		}
	}
	now := time.Now()
	s.writer.Lock()
	defer s.writer.Unlock()
	s.persist(now, []Record{{At: now.UnixMilli(), Kind: kind, Device: device, Channel: channel}}, nil)
}

func (s *Service) Exit(now time.Time, device, exit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	if s.view.Session == nil || s.view.Session.Device != device {
		return
	}
	switch exit {
	case "loopback", "direct", "explicit-proxy":
	default:
		exit = "unknown"
	}
	s.enqueue(Record{At: now.UnixMilli(), Kind: "exit_observed", Device: device, Reason: exit})
}

func (s *Service) Bridge(now time.Time, device string, opened bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	if s.view.Session == nil || s.view.Session.Device != device {
		return
	}
	kind := "bridge_closed"
	if opened {
		kind = "bridge_opened"
	}
	s.enqueue(Record{At: now.UnixMilli(), Kind: kind, Device: device, Channel: "tailnet"})
}

func (s *Service) Tick(ctx context.Context, now time.Time, source func() Source) {
	s.mu.Lock()
	s.expire(now)
	if s.view.Disabled || now.Before(s.next) || !s.active.CompareAndSwap(false, true) {
		s.mu.Unlock()
		return
	}
	interval := regularInterval
	if s.view.Session != nil {
		interval = time.Second
	}
	s.next = now.Add(interval)
	session := s.view.Session
	s.mu.Unlock()
	captured := source()
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		defer s.active.Store(false)
		s.sample(ctx, captured, interval, session)
	}()
}

func (s *Service) sample(ctx context.Context, source Source, interval time.Duration, session *Session) {
	var reading Reading
	var err error
	if source.Read != nil {
		sampleCtx, done := context.WithTimeout(ctx, min(2*time.Second, interval))
		reading, err = source.Read(sampleCtx)
		if err != nil && sampleCtx.Err() != nil {
			err = sampleCtx.Err()
		}
		done()
	}
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	var records []Record
	paths := []Path{}
	gap := ""
	if source.Read == nil || err != nil {
		gap = gapReason(err)
		if s.gap != gap {
			records = append(records, Record{At: now.UnixMilli(), Kind: "gap", Reason: gap})
		}
		s.tracker = Tracker{}
	} else {
		records, paths = s.tracker.update(now, reading, 3*regularInterval)
		if s.gap != "" {
			records = append(records, Record{At: now.UnixMilli(), Kind: "resumed"})
		}
	}
	s.gap = gap
	var trend *ResourceTrend
	if s.resources.due(now) {
		var usage *Usage
		if !reading.Engine.IsZero() && gap == "" {
			usage = processUsage(source.EnginePID)
		}
		trend = s.resources.add(now, reading.Engine, usage)
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	if trend != nil {
		s.view.Resources = trend
	}
	s.expire(now)
	if s.view.Session != session {
		session = nil
	}
	s.view.At, s.view.Paths, s.view.Gap = now.UnixMilli(), paths, gap
	deep := s.takeEvents(now)
	writeGap := s.view.WriteGap
	s.mu.Unlock()
	// Device events also capture connections shorter than the regular sample interval.
	var transitions []Record
	if err == nil && source.Read != nil && source.Events != nil {
		transitions = s.engineEvents(ctx, source, reading.Engine)
	}
	if session != nil {
		for _, item := range records {
			if item.Device == "" || item.Device == session.Device {
				item.Device = session.Device
				deep = append(deep, item)
			}
		}
		for _, item := range transitions {
			if item.Device == session.Device && item.At >= session.Started && item.At < session.Expires {
				deep = append(deep, item)
			}
		}
		if now.Sub(s.lastUsage) >= regularInterval {
			s.lastUsage = now
			agent, engine := processUsage(os.Getpid()), processUsage(source.EnginePID)
			if agent != nil || engine != nil {
				deep = append(deep, Record{At: now.UnixMilli(), Kind: "resources", Device: session.Device, Agent: agent, Engine: engine})
			}
		}
	}
	regular := append(transitions, s.series.add(now, records)...)
	if writeGap {
		regular = append(regular, Record{At: now.UnixMilli(), Kind: "gap", Reason: "storage_unavailable"})
	}
	s.persist(now, regular, deep)
}

func (s *Service) engineEvents(ctx context.Context, source Source, engine time.Time) []Record {
	if engine != s.eventEngine {
		s.eventEngine, s.eventID = engine, 0
	}
	bounded, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	events, err := source.Events(bounded, s.eventID)
	if err != nil {
		return nil // The engine long-polls when there are no events to return.
	}
	var records []Record
	for _, event := range events {
		s.eventID = max(s.eventID, event.ID)
		when := event.At.UnixMilli()
		if event.Device == "" || when < engine.UnixMilli() {
			continue
		}
		kind := "engine_disconnected"
		if event.Opened {
			kind = "engine_connected"
		}
		records = append(records, Record{At: when, Device: event.Device, Kind: kind})
	}
	return records
}

func (s *Service) takeEvents(now time.Time) []Record {
	items := s.pending
	s.pending = nil
	if s.dropped {
		items = append(items, Record{At: now.UnixMilli(), Kind: "gap", Reason: "event_queue_full"})
		s.dropped = false
	}
	return items
}

func (s *Service) persist(now time.Time, regular, deep []Record) {
	prune := now.Sub(s.lastPrune) >= time.Hour
	if len(regular) == 0 && len(deep) == 0 && !prune {
		return
	}
	failed := false
	if len(regular) != 0 || prune {
		failed = s.disk.append("regular", regular, now) != nil
	}
	if len(deep) != 0 || prune {
		failed = s.disk.append("diagnostic", deep, now) != nil || failed
	}
	if prune && !failed {
		s.lastPrune = now
	}
	s.mu.Lock()
	s.view.WriteGap = failed
	s.mu.Unlock()
}

// A first-page read or export can immediately follow Stop, before the next
// sampler tick. Wait for any in-flight batch and publish queued events once.
func (s *Service) flushEvents(now time.Time) {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	events := s.takeEvents(now)
	s.mu.Unlock()
	if len(events) != 0 && s.disk.append("diagnostic", events, now) != nil {
		s.mu.Lock()
		s.view.WriteGap = true
		s.mu.Unlock()
	}
}

func (s *Service) Query(query Query) (Page, error) {
	now := time.Now()
	if query.Mode == "diagnostic" && query.Cursor == nil && query.From <= query.To {
		s.flushEvents(now)
	}
	page, err := s.disk.query(query, now)
	s.mu.Lock()
	page.WriteGap = s.view.WriteGap
	s.mu.Unlock()
	return page, err
}

func (s *Service) Close() {
	s.worker.Wait()
	s.writer.Lock()
	defer s.writer.Unlock()
	now := time.Now()
	s.mu.Lock()
	s.finish(now, "shutdown")
	deep := s.takeEvents(now)
	s.mu.Unlock()
	if !s.view.Disabled {
		s.persist(now, s.series.flush(), deep)
	}
}

func (s *Series) flush() []Record {
	items := make([]Record, 0, len(s.totals))
	for _, item := range s.totals {
		items = append(items, item)
	}
	s.totals = nil
	return items
}

func (s *Series) add(now time.Time, records []Record) []Record {
	minute := now.Truncate(time.Minute)
	var finished []Record
	if s.minute != minute || s.totals == nil {
		finished = s.flush()
		s.minute, s.totals = minute, make(map[Path]Record)
	}
	intervals := make(map[Path]int64)
	for _, item := range records {
		if item.Kind != "traffic" {
			finished = append(finished, item)
			continue
		}
		key := Path{Device: item.Device, Channel: item.Channel, Path: item.Path}
		total, known := s.totals[key]
		if !known {
			total = Record{At: minute.UnixMilli(), Kind: "traffic", Device: item.Device, Channel: item.Channel, Path: item.Path}
		}
		total.In, total.Out = total.In+item.In, total.Out+item.Out
		s.totals[key] = total
		intervals[key] = max(intervals[key], item.IntervalMS)
	}
	for key, elapsed := range intervals {
		total := s.totals[key]
		total.IntervalMS += elapsed
		s.totals[key] = total
	}
	return finished
}
