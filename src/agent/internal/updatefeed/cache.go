package updatefeed

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cache belongs to a single long-lived updater, never to a process-wide
// registry of accounts. The last result and a small set of per-account
// cooldowns are retained without storing the original credential.
type Cache struct {
	mu      sync.Mutex
	last    *check
	active  map[checkKey]*check
	limited map[[32]byte]time.Time
}

type check struct {
	key     checkKey
	done    chan struct{}
	version string
	err     error
	expires time.Time
}

type checkKey struct {
	kind, current, publicKey string
	account                  [32]byte
}

func (c Client) Latest(ctx context.Context, kind, current string) (string, error) {
	return c.check(ctx, kind, current, false)
}

// Refresh bypasses successful cached checks but not in-flight work or a
// server's explicit cooldown. Download and offline verification never rely on it.
func (c Client) Refresh(ctx context.Context, kind, current string) (string, error) {
	return c.check(ctx, kind, current, true)
}

func (c Client) check(ctx context.Context, kind, current string, force bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cache := c.Cache
	if cache == nil {
		return c.latest(ctx, kind, current)
	}
	if err := c.cooldown(); err != nil {
		return "", err
	}
	key := checkKey{kind, current, c.PublicKey, sha256.Sum256([]byte(c.Token))}
	cache.mu.Lock()
	if job := cache.active[key]; job != nil {
		cache.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-job.done:
			return job.version, job.err
		}
	}
	if last := cache.last; last != nil && last.key == key {
		if !force && time.Now().Before(last.expires) {
			cache.mu.Unlock()
			return last.version, nil
		}
		cache.last = nil
	}
	if cache.active == nil {
		cache.active = make(map[checkKey]*check)
	}
	job := &check{key: key, done: make(chan struct{})}
	cache.active[key] = job
	cache.mu.Unlock()
	version, err := c.latest(ctx, kind, current)
	cache.mu.Lock()
	delete(cache.active, key)
	job.version, job.err = version, err
	if err == nil && current != "" {
		job.expires = time.Now().Add(time.Minute)
		cache.last = job
	}
	close(job.done)
	cache.mu.Unlock()
	return version, err
}

type rateLimit struct{ until time.Time }

func (e *rateLimit) Error() string {
	return fmt.Sprintf("GitHub 暂时限制了更新请求，预计 %s 可重试，也可导入离线更新包", e.until.Format("2006-01-02 15:04:05 MST"))
}

func RetryAt(err error) int64 {
	var limit *rateLimit
	if errors.As(err, &limit) {
		return limit.until.Unix()
	}
	return 0
}

func (c Client) cooldown() error {
	if c.Cache == nil {
		return nil
	}
	c.Cache.mu.Lock()
	defer c.Cache.mu.Unlock()
	if until := c.Cache.limited[sha256.Sum256([]byte(c.Token))]; time.Now().Before(until) {
		return &rateLimit{until}
	}
	return nil
}

func (c Client) limitError(res *http.Response) error {
	retry := res.Header.Get("Retry-After")
	exhausted := res.Header.Get("X-RateLimit-Remaining") == "0"
	if res.StatusCode == http.StatusForbidden && !exhausted && retry == "" {
		// Secondary limits can return 403 with no Retry-After header.
		// Inspect only the category, never display the raw response.
		var body struct{ Message string }
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&body) != nil || !strings.Contains(strings.ToLower(body.Message), "rate limit") {
			return errors.New("GitHub 拒绝访问，请检查更新凭据及仓库读取权限")
		}
	}
	now := time.Now()
	var until time.Time
	if seconds, err := strconv.ParseInt(retry, 10, 32); err == nil && seconds > 0 {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(retry); err == nil {
		until = date
	}
	if exhausted || !until.After(now) {
		if epoch, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && time.Unix(epoch, 0).After(until) {
			until = time.Unix(epoch, 0)
		}
	}
	if !until.After(now) {
		until = now.Add(time.Minute)
	}
	if until.Nanosecond() != 0 {
		until = until.Truncate(time.Second).Add(time.Second)
	}
	if c.Cache != nil {
		c.Cache.mu.Lock()
		defer c.Cache.mu.Unlock()
		if c.Cache.limited == nil {
			c.Cache.limited = make(map[[32]byte]time.Time)
		}
		for id, deadline := range c.Cache.limited {
			if !deadline.After(now) {
				delete(c.Cache.limited, id)
			}
		}
		key := sha256.Sum256([]byte(c.Token))
		if prior, ok := c.Cache.limited[key]; ok && prior.After(until) {
			until = prior
		} else if ok || len(c.Cache.limited) < 16 {
			c.Cache.limited[key] = until
		}
	}
	return &rateLimit{until}
}
