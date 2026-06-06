package session

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// Message is a single turn in the edit conversation.
type Message struct {
	Role    string `json:"role"`    // "user" or "assistant"
	Content string `json:"content"`
}

// Session holds the state for a single generated landing page.
type Session struct {
	ID        string    `json:"id"`
	HTML      string    `json:"html"`
	History   []Message `json:"history"`
	Version   int       `json:"version"`
	Snapshots []string  `json:"snapshots"` // last 5 HTML versions
	CreatedAt time.Time `json:"createdAt"`

	mu sync.Mutex
}

// Store is a concurrency-safe session store backed by sync.Map.
type Store struct {
	sessions sync.Map
}

// NewStore creates an empty session store.
func NewStore() *Store {
	return &Store{}
}

// Create allocates a new session with a unique ID and stores it.
func (s *Store) Create() *Session {
	sess := &Session{
		ID:        uuid.NewString(),
		History:   []Message{},
		Version:   0,
		Snapshots: []string{},
		CreatedAt: time.Now(),
	}
	s.sessions.Store(sess.ID, sess)
	return sess
}

// Get returns the session with the given ID, if it exists.
func (s *Store) Get(id string) (*Session, bool) {
	v, ok := s.sessions.Load(id)
	if !ok {
		return nil, false
	}
	return v.(*Session), true
}

// UpdateHTML sets the HTML for a session, pushing the previous HTML onto the
// snapshot stack (capped at the last 5 versions) and bumping the version.
func (s *Store) UpdateHTML(id, html string) {
	sess, ok := s.Get(id)
	if !ok {
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()

	if sess.HTML != "" {
		sess.Snapshots = append(sess.Snapshots, sess.HTML)
		if len(sess.Snapshots) > 5 {
			sess.Snapshots = sess.Snapshots[len(sess.Snapshots)-5:]
		}
	}
	sess.HTML = html
	sess.Version++
}

// AddMessage appends a message to the session's history.
func (s *Store) AddMessage(id string, msg Message) {
	sess, ok := s.Get(id)
	if !ok {
		return
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.History = append(sess.History, msg)
}

// Rollback restores the most recent snapshot and returns the restored HTML.
// If there are no snapshots, the current HTML is returned unchanged.
func (s *Store) Rollback(id string) string {
	sess, ok := s.Get(id)
	if !ok {
		return ""
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()

	if len(sess.Snapshots) == 0 {
		return sess.HTML
	}
	last := sess.Snapshots[len(sess.Snapshots)-1]
	sess.Snapshots = sess.Snapshots[:len(sess.Snapshots)-1]
	sess.HTML = last
	if sess.Version > 0 {
		sess.Version--
	}
	return last
}

// Delete removes a session from the store.
func (s *Store) Delete(id string) {
	s.sessions.Delete(id)
}

// StartCleanup launches a background goroutine that periodically removes
// sessions older than the given TTL.
func (s *Store) StartCleanup(ttl time.Duration) {
	go func() {
		ticker := time.NewTicker(ttl / 4)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			s.sessions.Range(func(key, value any) bool {
				sess := value.(*Session)
				if now.Sub(sess.CreatedAt) > ttl {
					s.sessions.Delete(key)
				}
				return true
			})
		}
	}()
}
