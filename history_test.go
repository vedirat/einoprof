package einoprof

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	cb "github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/schema"
)

func recordChat(p *Profiler, in []*schema.Message) {
	info := &cb.RunInfo{Component: "ChatModel"}
	ctx := p.OnStart(context.Background(), info, in)
	p.OnEnd(ctx, info, schema.AssistantMessage("answer", nil))
}

func restored(t *testing.T, h history, s *span) []byte {
	t.Helper()
	if s.History == 0 {
		return s.Input
	}
	var parts []json.RawMessage
	for id := s.History; id != 0; {
		node := h.Nodes[id-1]
		parts = append(parts, h.Messages[node.Message-1])
		id = node.Prev
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	b, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestHistorySnapshots(t *testing.T) {
	dir := t.TempDir()
	p := Start(Config{Dir: dir})
	system, user := schema.SystemMessage("rules"), schema.UserMessage("question")
	answer, tool := schema.AssistantMessage("answer", nil), schema.ToolMessage("result", "call")
	var want [][]byte
	step := func(in []*schema.Message) {
		want = append(want, freeze(in))
		recordChat(p, in)
	}
	step([]*schema.Message{system, user})
	step([]*schema.Message{system, user, answer, tool})
	step([]*schema.Message{system, user, answer, tool})
	step([]*schema.Message{system, schema.SystemMessage("summary"), user})
	step([]*schema.Message{tool, user, user})
	user.Content = "edited"
	step([]*schema.Message{system, user})
	step([]*schema.Message{})
	step(nil)
	if len(p.store.Messages) != 6 || len(p.store.Nodes) != 10 {
		t.Fatal(p.store.history)
	}
	path, err := p.SaveJSON()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(b, []byte("question")) != 1 {
		t.Fatal("repeated message body")
	}
	r, err := collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range want {
		if got := restored(t, r.history, r.Spans[i]); !bytes.Equal(got, w) {
			t.Fatalf("step %d: got %s want %s", i, got, w)
		}
	}
}

func TestHistoryParallelBranches(t *testing.T) {
	p := Start()
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recordChat(p, []*schema.Message{schema.SystemMessage("shared"), schema.UserMessage(strings.Repeat("x", i+1))})
		}()
	}
	wg.Wait()
	if len(p.store.Messages) != 33 || len(p.store.Nodes) != 33 {
		t.Fatal("shared prefix duplicated")
	}
	heads := map[int]bool{}
	for _, s := range p.spans {
		if heads[s.History] || p.store.Nodes[s.History-1].Prev != 1 {
			t.Fatal("branch mixed up")
		}
		heads[s.History] = true
	}
}

func TestHistoryMergeVersions(t *testing.T) {
	dir := t.TempDir()
	legacy := fragment{Version: 1, Run: runInfo{Started: time.Unix(1, 0), RunID: "old"}, Spans: []*span{{Kind: "ChatModel", ID: 1, Input: freeze("legacy")}}}
	if err := os.WriteFile(filepath.Join(dir, "old"+fragmentSuffix), freeze(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"first", "second"} {
		p := Start(Config{Dir: dir})
		p.start = time.Unix(int64(i+2), 0)
		recordChat(p, []*schema.Message{schema.SystemMessage("rules"), schema.UserMessage(name)})
		if _, err := p.SaveJSON(); err != nil {
			t.Fatal(err)
		}
	}
	r, err := collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"legacy", "first", "second"} {
		if !bytes.Contains(restored(t, r.history, r.Spans[i]), []byte(name)) {
			t.Fatal("wrong input", i)
		}
	}
}

func TestHistoryRejectsInvalidReferences(t *testing.T) {
	for _, node := range []historyNode{{1, 1}, {-1, 1}, {0, 0}, {0, 2}} {
		f := fragment{Version: 2, history: history{Nodes: []historyNode{node}, Messages: []json.RawMessage{freeze("x")}}}
		if f.validateHistory() == nil {
			t.Fatal(node)
		}
	}
	f := fragment{Version: 2, Spans: []*span{{Kind: "ChatModel", History: 1}}}
	if f.validateHistory() == nil {
		t.Fatal("missing node")
	}
}

func TestHistoryGrowth(t *testing.T) {
	p := Start()
	var messages []*schema.Message
	var expanded int
	for i := range 100 {
		messages = append(messages, schema.UserMessage(strings.Repeat("a", 1024)+string(rune('A'+i))))
		recordChat(p, messages)
		expanded += len(freeze(messages))
	}
	compact := freeze(report{history: p.store.history, Spans: p.spans})
	t.Logf("100 calls: %d bytes expanded inputs, %d bytes compact report JSON", expanded, len(compact))
	if len(p.store.Nodes) != 100 || len(p.store.Messages) != 100 || len(compact) > expanded/20 {
		t.Fatal("unexpected growth")
	}
}
