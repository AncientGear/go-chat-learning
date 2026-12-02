package main

import (
	"crypto/rand"
	"errors"
	"slices"
	"sync"
)

const (
	maxConversations = 100 // least recently used idle conversations are forgotten first
	maxPageTurns     = 20  // turns kept for the page
	maxContextTurns  = 6   // answered turns replayed to the model
)

var errBusy = errors.New("a previous question is still being answered")

// turn is what the page shows. Failed and abstained turns are shown but never
// sent back to the model, so it only remembers evidence-backed answers.
type turn struct {
	Question, Answer, Query, Notice string
	Sources                         []source
	Steps                           []step // per model request
	Usage                           usage  // all model requests of the turn
}

// chatUsage is what the whole conversation has spent, including turns no
// longer shown on the page and turns without an answer.
type chatUsage struct {
	usage
	Questions int
}

type conversation struct {
	session  string      // stable X-OpenCode-Session for the provider
	turns    []turn      // page history
	context  [][]message // per answered turn: user, tool call, tool result, answer
	busy     bool        // one turn at a time per conversation
	spent    chatUsage
	lastUsed uint64
}

// store keeps conversations in memory only: restarting the server forgets them.
type store struct {
	mu    sync.Mutex
	byID  map[string]*conversation
	clock uint64
}

func newStore() *store { return &store{byID: map[string]*conversation{}} }

// begin reserves a conversation for one turn and returns the model context to replay.
// An unknown or evicted ID starts a new conversation with a new ID.
func (s *store) begin(id string) (string, *conversation, []message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock++
	c, ok := s.byID[id]
	if !ok {
		if len(s.byID) >= maxConversations {
			s.evictLocked()
		}
		id = rand.Text()
		c = &conversation{session: rand.Text()}
		s.byID[id] = c
	}
	c.lastUsed = s.clock
	if c.busy {
		return id, nil, nil, errBusy
	}
	c.busy = true
	var history []message
	for _, msgs := range c.context {
		history = append(history, msgs...)
	}
	return id, c, history, nil
}

// finish records the turn and releases the conversation. answered is nil
// unless the turn produced an evidence-backed answer.
func (s *store) finish(c *conversation, t turn, answered []message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.busy = false
	c.spent.usage = c.spent.add(t.Usage)
	c.spent.Questions++
	c.turns = append(c.turns, t)
	if len(c.turns) > maxPageTurns {
		c.turns = slices.Clone(c.turns[len(c.turns)-maxPageTurns:])
	}
	if answered != nil {
		c.context = append(c.context, answered)
		if len(c.context) > maxContextTurns {
			c.context = slices.Clone(c.context[len(c.context)-maxContextTurns:])
		}
	}
}

// snapshot reads the page turns and the chat total under one lock, so a turn
// finishing concurrently can never make them disagree.
func (s *store) snapshot(id string) ([]turn, chatUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.byID[id]; ok {
		return slices.Clone(c.turns), c.spent
	}
	return nil, chatUsage{}
}

func (s *store) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}

// evictLocked forgets the least recently used idle conversation. A busy one is
// never evicted: that would lose its answer and let its cookie start a second
// turn. If every conversation is busy, the store briefly exceeds the limit;
// each busy conversation is an in-flight request, already bounded by timeouts.
func (s *store) evictLocked() {
	var oldestID string
	var oldest *conversation
	for id, c := range s.byID {
		if !c.busy && (oldest == nil || c.lastUsed < oldest.lastUsed) {
			oldestID, oldest = id, c
		}
	}
	if oldest != nil {
		delete(s.byID, oldestID)
	}
}
