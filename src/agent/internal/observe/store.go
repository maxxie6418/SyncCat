package observe

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const segmentSize = 256 << 10

type retention struct {
	age   time.Duration
	bytes int64
}

var retentionByMode = map[string]retention{
	"regular":    {7 * 24 * time.Hour, 32 << 20},
	"diagnostic": {14 * 24 * time.Hour, 64 << 20},
}

type store struct {
	root string
	mu   sync.Mutex // One writer; protected secret shared with filtered queries.
	key  []byte
}

type Cursor struct {
	Segment int64 `json:"segment"`
	Before  int   `json:"before"`
}

type Query struct {
	ConnectionsOnly bool    `json:"connectionsOnly,omitempty"`
	Mode            string  `json:"mode"`
	Device          string  `json:"deviceId"`
	From            int64   `json:"from"`
	To              int64   `json:"to"`
	Cursor          *Cursor `json:"cursor,omitempty"`
}

type Page struct {
	Records  []Record `json:"records"`
	Next     *Cursor  `json:"next,omitempty"`
	Gap      bool     `json:"gap"`
	WriteGap bool     `json:"writeGap,omitempty"`
}

type segment struct {
	id   int64
	path string
	size int64
}

func (s *store) secret(create bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	file := filepath.Join(s.root, "peer-alias.key")
	key, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) && create {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err == nil {
			err = os.WriteFile(file, key, 0600)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("网络记录的设备代号密钥不可用。")
	}
	s.key = key
	return key, nil
}

func alias(key []byte, device string) string {
	if device == "" {
		return ""
	}
	digest := hmac.New(sha256.New, key)
	_, _ = digest.Write([]byte(device))
	return hex.EncodeToString(digest.Sum(nil)[:12])
}

func segments(dir string) ([]segment, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []segment
	for _, entry := range entries {
		base, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if !ok || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		id, err := strconv.ParseInt(base, 10, 64)
		if err != nil || id <= 0 || base != strconv.FormatInt(id, 10) {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			result = append(result, segment{id, filepath.Join(dir, entry.Name()), info.Size()})
		}
	}
	slices.SortFunc(result, func(a, b segment) int { return time.UnixMilli(a.id).Compare(time.UnixMilli(b.id)) })
	return result, nil
}

func prune(files []segment, limits retention, now time.Time, incoming int64) ([]segment, error) {
	total := incoming
	for _, part := range files {
		total += part.size
	}
	cutoff := now.Add(-limits.age).UnixMilli()
	for len(files) != 0 && (files[0].id < cutoff || total > limits.bytes) {
		if err := os.Remove(files[0].path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		total -= files[0].size
		files = files[1:]
	}
	return files, nil
}

func (s *store) append(mode string, records []Record, now time.Time) error {
	dir := filepath.Join(s.root, mode)
	files, err := segments(dir)
	if err != nil {
		return err
	}
	limits := retentionByMode[mode]
	if len(records) == 0 {
		_, err = prune(files, limits, now, 0)
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	key, err := s.secret(true)
	if err != nil {
		return err
	}
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	for _, item := range records {
		item.Device = alias(key, item.Device)
		if err := encoder.Encode(item); err != nil {
			return err
		}
	}
	if payload.Len() > segmentSize {
		middle := len(records) / 2
		if err := s.append(mode, records[:middle], now); err != nil {
			return err
		}
		return s.append(mode, records[middle:], now)
	}
	files, err = prune(files, limits, now, int64(payload.Len()))
	if err != nil {
		return err
	}
	id := now.UnixMilli()
	filename := filepath.Join(dir, fmt.Sprintf("%d.jsonl", id))
	if len(files) != 0 {
		last := files[len(files)-1]
		if last.size+int64(payload.Len()) <= segmentSize && now.UnixMilli()-last.id < time.Hour.Milliseconds() && completeSegment(last) {
			filename = last.path
		} else if last.id >= id {
			filename = filepath.Join(dir, fmt.Sprintf("%d.jsonl", last.id+1))
		}
	}
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(payload.Bytes())
	return errors.Join(err, file.Close())
}

func completeSegment(part segment) bool {
	if part.size == 0 {
		return true
	}
	file, err := os.Open(part.path)
	if err != nil {
		return false
	}
	defer file.Close()
	var tail [1]byte
	_, err = file.ReadAt(tail[:], part.size-1)
	return err == nil && tail[0] == '\n'
}

func (s *store) query(query Query, now time.Time) (Page, error) {
	page := Page{Records: []Record{}}
	limits, found := retentionByMode[query.Mode]
	if !found || query.To < query.From || query.Cursor != nil && (query.Cursor.Segment <= 0 || query.Cursor.Before < 0) {
		return page, errors.New("网络记录查询范围无效。")
	}
	files, err := segments(filepath.Join(s.root, query.Mode))
	if err != nil || len(files) == 0 {
		return page, err
	}
	var device string
	if query.Device != "" {
		key, err := s.secret(false)
		if err != nil {
			return page, err
		}
		device = alias(key, query.Device)
	}
	cutoff := max(query.From, now.Add(-limits.age).UnixMilli())
	read := 0
	for i := len(files) - 1; i >= 0; i-- {
		part := files[i]
		if part.id < cutoff-time.Hour.Milliseconds() {
			break
		}
		if query.Cursor != nil && (part.id > query.Cursor.Segment || part.id == query.Cursor.Segment && query.Cursor.Before == 0) {
			continue
		}
		if part.id > query.To+time.Hour.Milliseconds() || part.size > segmentSize {
			page.Gap = page.Gap || part.size > segmentSize
			continue
		}
		data, err := os.ReadFile(part.path)
		if err != nil {
			page.Gap = true
			continue
		}
		cut := bytes.LastIndexByte(data, '\n') + 1
		page.Gap = page.Gap || cut != len(data)
		lines := bytes.Split(data[:cut], []byte{'\n'})
		before := len(lines) - 1
		if query.Cursor != nil && part.id == query.Cursor.Segment {
			before = min(before, query.Cursor.Before)
		}
		for line := before - 1; line >= 0; line-- {
			var record Record
			if json.Unmarshal(lines[line], &record) != nil {
				page.Gap = true
				continue
			}
			if query.ConnectionsOnly && (record.Kind == "traffic" || record.Kind == "resources") {
				continue
			}
			if record.At >= cutoff && record.At <= query.To && (device == "" || record.Device == "" || record.Device == device) {
				page.Records = append(page.Records, record)
				if len(page.Records) == 100 {
					page.Next = &Cursor{Segment: part.id, Before: line}
					return page, nil
				}
			}
		}
		read++
		if read == 4 && i > 0 {
			page.Next = &Cursor{Segment: part.id}
			break
		}
	}
	return page, nil
}
