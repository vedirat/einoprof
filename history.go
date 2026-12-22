package einoprof

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

// IDs start at 1. A zero prefix represents the empty conversation.
// Intern both the messages and the prefixes so branches can share either.
type historyNode struct {
	Prev    int
	Message int
}

type history struct {
	Messages []json.RawMessage `json:",omitempty"`
	Nodes    []historyNode     `json:",omitempty"`
}

type historyStore struct {
	history
	messages map[string]int
	nodes    map[historyNode]int
}

func (p *Profiler) recordMessages(s *span, messages []*schema.Message) {
	// Callers may mutate or reuse message pointers between callbacks.
	// Snapshot by value outside the lock, including custom JSON marshalers.
	// Reuse one scratch buffer. Keep only IDs for known messages and stage
	// new bytes until all messages encode successfully.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	ids := make([]int, len(messages))
	var pending []json.RawMessage
	h := &p.store
	for i, m := range messages {
		buf.Reset()
		if err := enc.Encode(m); err != nil {
			s.Input, _ = json.Marshal(err.Error())
			return
		}
		b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
		p.mu.Lock()
		ids[i] = h.messages[string(b)]
		p.mu.Unlock()
		if ids[i] == 0 {
			pending = append(pending, bytes.Clone(b))
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if h.messages == nil {
		h.messages = make(map[string]int)
		h.nodes = make(map[historyNode]int)
	}
	for _, id := range ids {
		if id == 0 {
			// Another branch or an earlier occurrence may have inserted it.
			b := pending[0]
			pending = pending[1:]
			id = h.messages[string(b)]
			if id == 0 {
				h.Messages = append(h.Messages, b)
				id = len(h.Messages)
				h.messages[string(b)] = id
			}
		}
		node := historyNode{Prev: s.History, Message: id}
		head := h.nodes[node]
		if head == 0 {
			h.Nodes = append(h.Nodes, node)
			head = len(h.Nodes)
			h.nodes[node] = head
		}
		s.History = head
	}
}

func (f fragment) validateHistory() error {
	if f.Version == 1 && (len(f.Nodes) != 0 || len(f.Messages) != 0) {
		return fmt.Errorf("unexpected history in version 1")
	}
	for i, node := range f.Nodes {
		if node.Prev < 0 || node.Prev > i || node.Message < 1 || node.Message > len(f.Messages) {
			return fmt.Errorf("invalid history node %d", i+1)
		}
	}
	for _, s := range f.Spans {
		if s.History < 0 || s.History > len(f.Nodes) ||
			(s.History != 0 && (s.Kind != "ChatModel" || string(s.Input) != "null" && len(s.Input) != 0)) {
			return fmt.Errorf("invalid history for span %d", s.ID)
		}
	}
	return nil
}

// Rebase fragment-local references before appending the spans.
func (r *report) appendHistory(f fragment) {
	base := len(r.Nodes)
	for _, node := range f.Nodes {
		if node.Prev != 0 {
			node.Prev += base
		}
		node.Message += len(r.Messages)
		r.Nodes = append(r.Nodes, node)
	}
	r.Messages = append(r.Messages, f.Messages...)
	for _, s := range f.Spans {
		if s.History != 0 {
			s.History += base
		}
	}
}
