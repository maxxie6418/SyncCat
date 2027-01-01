package sharing

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

type Impact struct {
	Spaces      []string `json:"spaces"`
	Links       int      `json:"links"`
	Clients     int      `json:"clients"`
	Writes      int      `json:"writes"`
	Fingerprint string   `json:"-"`
}

func (s *Service) policies() ([]policy, error) {
	rows, e := s.db.Query("SELECT space,body FROM rules ORDER BY space")
	if e != nil {
		return nil, ErrStore
	}
	defer rows.Close()
	var rules []policy
	for rows.Next() {
		var space string
		var body []byte
		var p policy
		if rows.Scan(&space, &body) != nil || json.Unmarshal(body, &p) != nil || p.Space != space {
			return nil, ErrStore
		}
		rules = append(rules, p)
	}
	return rules, rows.Err()
}
func (s *Service) Impact() (Impact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := Impact{Spaces: []string{}, Writes: len(s.uploadSlots)}
	rules, e := s.policies()
	if e != nil {
		return i, e
	}
	hash := sha256.New()
	for _, p := range rules {
		_ = json.NewEncoder(hash).Encode(p)
		if p.Link != nil || p.AI || p.Area || len(p.Clients) > 0 {
			i.Spaces = append(i.Spaces, p.Space)
		}
		if p.Link != nil && !p.Link.Invalid && (p.Link.Expires == 0 || p.Link.Expires > s.now().UnixMilli()) {
			i.Links++
		}
		i.Clients += len(p.Clients)
	}
	i.Fingerprint = fmt.Sprintf("%x", hash.Sum(nil))
	return i, nil
}

// Retain files and directory selections, invalidate queued revisions and grants.
func (s *Service) RevokeHost() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rules, e := s.policies()
	if e != nil {
		return e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return ErrStore
	}
	defer tx.Rollback()
	for _, p := range rules {
		p.Revision++
		p.LastRequest = ""
		p.LastOp = ""
		p.AI = false
		p.Area = false
		p.Link = nil
		p.Clients = nil
		if saveRule(tx, p) != nil {
			return ErrStore
		}
	}
	if tx.Commit() != nil {
		return ErrStore
	}
	clear(s.sessions)
	return nil
}
