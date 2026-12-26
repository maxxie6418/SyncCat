package syncthing

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"time"
)

const queuePageSize = 12

type QueueFile struct {
	RemoteBlocks int64  `json:"remoteBlocks,omitempty"`
	Space        string `json:"space"`
	Path         string `json:"path"`
	Direction    string `json:"direction"`
	State        string `json:"state"`
	Device       string `json:"device,omitempty"`
	Size         *int64 `json:"size,omitempty"`
	Done         *int64 `json:"done,omitempty"`
	Rate         *int64 `json:"rate,omitempty"`
	Reason       string `json:"reason,omitempty"`
	blocks       int64
}

type FileQueue struct {
	Items   []QueueFile    `json:"items"`
	Partial bool           `json:"partial"`
	Recent  []TrayTransfer `json:"recent,omitempty"`
	Spaces  []Space        `json:"-"`
}

type neededFile struct {
	Name      string
	Size      *int64
	NumBlocks int64
	Type      json.RawMessage
	Deleted   bool
	Ignored   bool
	Invalid   bool
}

type neededFiles struct {
	Progress, Queued, Rest []neededFile
}

func (api engineAPI) need(ctx context.Context, space string) (neededFiles, error) {
	var need neededFiles
	query := url.Values{"folder": {space}, "perpage": {"12"}}
	err := api.rest(ctx, "GET", "db/need?"+query.Encode(), nil, &need)
	return need, err
}

func eligiblePath(name string) bool {
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name))
}

func (need neededFiles) tasks(space string, filesOnly bool) []QueueFile {
	var tasks []QueueFile
	seen := make(map[string]struct{})
	for i, files := range [][]neededFile{need.Progress, need.Queued, need.Rest} {
		for _, file := range files {
			name := filepath.ToSlash(file.Name)
			if !eligiblePath(name) || filesOnly && !file.isTransfer() {
				continue
			}
			if _, duplicate := seen[name]; duplicate {
				continue
			}
			seen[name] = struct{}{}
			task := QueueFile{Space: space, Path: name, Direction: "receive", State: "sync-waiting", Size: file.Size, blocks: file.NumBlocks}
			switch i {
			case 0:
				task.State = "syncing"
			case 1:
				task.Reason = "queued"
			case 2:
				task.Reason = "pending"
			}
			tasks = append(tasks, task)
		}
	}
	return tasks
}

func (need neededFiles) receiveTasks(space Space, filesOnly bool) []QueueFile {
	tasks := need.tasks(space.ID, filesOnly)
	// db/need may still have entries in Progress after a connection closes.
	// Keep pending work visible, without attributing live traffic to it.
	if space.State == sourceWaiting {
		for i := range tasks {
			tasks[i].State, tasks[i].Reason = sourceWaiting, "awaiting-device"
		}
	}
	return tasks
}

func (file neededFile) isTransfer() bool {
	if file.Deleted || file.Invalid || file.Ignored {
		return false
	}
	switch string(file.Type) {
	case "", `"FILE_INFO_TYPE_FILE"`, `"FILE"`, `"file"`, "0":
		return true
	default:
		return false
	}
}

// Only reuse recent observations for the file queue. Configuration, access
// checks and file names are always read live. Never serve these to Snapshot.
type queueSample struct {
	at     time.Time
	spaces map[string]Space
}

func newQueueSample(at time.Time, spaces []Space) queueSample {
	sample := queueSample{at: at, spaces: make(map[string]Space, len(spaces))}
	for _, s := range spaces {
		s.Members = slices.Clone(s.Members)
		s.Peers = slices.Clone(s.Peers)
		sample.spaces[s.ID] = s
	}
	return sample
}

func (q queueSample) apply(spaces []Space) bool {
	if time.Since(q.at) > time.Second || len(q.spaces) != len(spaces) {
		return false
	}
	for _, s := range spaces {
		old, ok := q.spaces[s.ID]
		if !ok || old.Path != s.Path || old.MarkerName != s.MarkerName || old.Mode != s.Mode ||
			old.Paused != s.Paused || !slices.Equal(old.Members, s.Members) {
			return false
		}
	}
	for i := range spaces {
		s := &spaces[i]
		old := q.spaces[s.ID]
		s.State, s.Issue, s.needItems, s.Peers = old.State, old.Issue, old.needItems, old.Peers
	}
	return true
}

func (m *Manager) queueSpaces(ctx context.Context) ([]Space, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if state, _ := m.status(ctx); state != "ready" || m.prepareNetwork(ctx) != nil {
		return nil, errUnavailable
	}
	spaces, err := m.spaces(ctx, false)
	if err != nil {
		return nil, errUnavailable
	}
	if m.queueSample.apply(spaces) {
		return spaces, nil
	}
	m.reviewMarkers(ctx, spaces)
	m.readStates(ctx, spaces)
	peers, stop := context.WithTimeout(ctx, 700*time.Millisecond)
	defer stop()
	observed, _ := m.connections(peers)
	m.observeSpaceProgress(peers, spaces, observed.Connections)
	return spaces, nil
}

// ActivityQueue is called under the same manager lock as a workspace snapshot.
// The file-level engine endpoints are bounded separately from routine polling.
func (m *Manager) ActivityQueue(ctx context.Context, allow func(context.Context, Space) (bool, error)) (FileQueue, error) {
	return m.QueueWithProgress(ctx, allow, false)
}
func (m *Manager) QueueWithProgress(ctx context.Context, allow func(context.Context, Space) (bool, error), remote bool) (FileQueue, error) {
	queue := FileQueue{Items: []QueueFile{}}
	spaces, err := m.queueSpaces(ctx)
	if err != nil {
		return queue, err
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	slices.SortStableFunc(spaces, func(a, b Space) int {
		if (a.State == "syncing") == (b.State == "syncing") {
			return 0
		}
		if a.State == "syncing" {
			return -1
		}
		return 1
	})
	localBudget, peerBudget := 4, 4
	for _, space := range spaces {
		if space.MarkerName == pendingMarker {
			continue
		}
		if allow != nil {
			allowed, err := allow(ctx, space)
			if err != nil {
				return FileQueue{}, err
			}
			if !allowed {
				continue
			}
		}
		queue.Spaces = append(queue.Spaces, space)
		if space.Paused || space.Issue != "" {
			continue
		}
		if space.Mode != "sendonly" && (space.needItems > 0 || space.State == "syncing") {
			if localBudget == 0 || ctx.Err() != nil {
				queue.Partial = true
			} else {
				localBudget--
				need, err := m.need(ctx, space.ID)
				queue.Partial = queue.Partial || err != nil || space.needItems > queuePageSize
				if err == nil {
					queue.Items = append(queue.Items, need.receiveTasks(space, true)...)
				}
			}
		}
		for _, peer := range space.Peers {
			if peer.Stale || peer.State != "valid" || peer.NeedItems == nil || *peer.NeedItems <= 0 {
				continue
			}
			if peerBudget == 0 || ctx.Err() != nil {
				queue.Partial = true
				break
			}
			peerBudget--
			items, err := m.remoteQueue(ctx, space.ID, peer.DeviceID)
			queue.Partial = queue.Partial || err != nil || *peer.NeedItems > queuePageSize
			if err == nil {
				queue.Items = append(queue.Items, items...)
			}
		}
	}
	m.attachDownloadProgress(ctx, queue.Items)
	if remote {
		m.attachRemoteProgress(ctx, queue.Items)
	}
	return queue, nil
}

func (api engineAPI) remoteQueue(ctx context.Context, space, device string) ([]QueueFile, error) {
	var page struct{ Files []neededFile }
	query := url.Values{"folder": {space}, "device": {device}, "perpage": {"12"}}
	if err := api.rest(ctx, "GET", "db/remoteneed?"+query.Encode(), nil, &page); err != nil {
		return nil, err
	}
	var tasks []QueueFile
	for _, file := range page.Files {
		name := filepath.ToSlash(file.Name)
		if eligiblePath(name) && file.isTransfer() {
			tasks = append(tasks, QueueFile{
				Space: space, Path: name, Direction: "send", Device: device,
				State: "sync-waiting", Size: file.Size, Reason: "remote-need", blocks: file.NumBlocks,
			})
		}
	}
	return tasks, nil
}

type downloadProgress struct {
	Total, BytesTotal, BytesDone, Pulled                                   int64
	CopiedFromOrigin, CopiedFromOriginShifted, CopiedFromElsewhere, Reused int64
}

func (sample downloadProgress) matches(size, blocks int64) bool {
	if sample.BytesTotal <= 0 || sample.BytesDone < 0 || sample.BytesDone > sample.BytesTotal {
		return false
	}
	if blocks > 0 && sample.Total != blocks {
		return false
	}
	// The engine estimates bytes from blocks. For an exact block multiple
	// its estimate can be one final block smaller than the indexed size.
	return sample.BytesTotal == size || blocks > 0 && size%blocks == 0 && sample.BytesTotal == size-size/blocks
}

func (api engineAPI) attachDownloadProgress(ctx context.Context, tasks []QueueFile) {
	if !slices.ContainsFunc(tasks, func(task QueueFile) bool { return task.State == "syncing" }) {
		return
	}
	var events []struct {
		Time time.Time
		Data map[string]map[string]downloadProgress
	}
	if api.rest(ctx, "GET", "events?events=DownloadProgress&limit=2&timeout=1", nil, &events) != nil || len(events) == 0 {
		return
	}
	latest := events[len(events)-1]
	if age := time.Since(latest.Time); age < 0 || age > 12*time.Second {
		return
	}
	var previous map[string]map[string]downloadProgress
	var seconds float64
	if len(events) > 1 {
		previous = events[len(events)-2].Data
		seconds = latest.Time.Sub(events[len(events)-2].Time).Seconds()
	}
	for i := range tasks {
		task := &tasks[i]
		if task.State != "syncing" || task.Size == nil {
			continue
		}
		name := task.Path
		sample, found := latest.Data[task.Space][name]
		if !found {
			name = filepath.FromSlash(name)
			sample, found = latest.Data[task.Space][name]
		}
		if !found || !sample.matches(*task.Size, task.blocks) {
			continue
		}
		done := int64(float64(sample.BytesDone) / float64(sample.BytesTotal) * float64(*task.Size))
		task.Done = &done
		before, found := previous[task.Space][name]
		if found && seconds > 0 && seconds <= 12 && before.matches(*task.Size, task.blocks) && before.BytesTotal == sample.BytesTotal &&
			sample.Pulled > before.Pulled && sample.BytesDone > before.BytesDone &&
			sample.Reused == before.Reused && sample.CopiedFromOrigin == before.CopiedFromOrigin &&
			sample.CopiedFromOriginShifted == before.CopiedFromOriginShifted &&
			sample.CopiedFromElsewhere == before.CopiedFromElsewhere {
			rate := int64(float64(sample.BytesDone-before.BytesDone) / seconds)
			task.Rate = &rate
		}
	}
}

// Only enrich live remote needs. A block report carries no version or source
// attribution, so never turn it into a percentage, byte rate or receipt.
func (api engineAPI) attachRemoteProgress(ctx context.Context, tasks []QueueFile) {
	if !slices.ContainsFunc(tasks, func(t QueueFile) bool { return t.Direction == "send" }) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	var events []struct {
		Time time.Time
		Type string
		Data struct {
			Device, Folder, ID string
			State              map[string]int64
		}
	}
	if api.rest(ctx, "GET", "events?events=RemoteDownloadProgress,DeviceConnected,DeviceDisconnected&limit=12&timeout=0", nil, &events) != nil {
		return
	}
	for i := range tasks {
		t := &tasks[i]
		if t.Direction != "send" {
			continue
		}
		for j := len(events) - 1; j >= 0; j-- {
			e := events[j]
			if e.Data.ID == t.Device && e.Type != "RemoteDownloadProgress" {
				break
			}
			if e.Type != "RemoteDownloadProgress" || e.Data.Folder != t.Space || e.Data.Device != t.Device {
				continue
			}
			age := time.Since(e.Time)
			blocks := e.Data.State[t.Path]
			if blocks == 0 {
				blocks = e.Data.State[filepath.FromSlash(t.Path)]
			}
			if age >= 0 && age <= 12*time.Second && blocks > 0 && (t.blocks == 0 || blocks <= t.blocks) {
				t.RemoteBlocks = blocks
				t.State = "syncing"
				t.Reason = "remote-progress"
			}
			break
		}
	}
}
