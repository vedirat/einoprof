package einoprof

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func sample(dir string, at time.Time) *Profiler {
	p := Start(Config{Dir: dir, RunName: "Repeated"})
	p.start = at
	p.spans = []*span{{ID: 1, Name: "Worker", Kind: "Agent", End: 100}, {ID: 2, Parent: 1, Name: "Model", Kind: "ChatModel", Prompt: 10, Start: 5, End: 20}, {ID: 3, Parent: 1, Name: "lookup", Kind: "Tool", CallID: "1", Start: 30, End: 50}}
	return p
}

func TestIndependentRuns(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	const count = 10
	var wg sync.WaitGroup
	for range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := sample(dir, now)
			path, err := p.SaveJSON()
			if err != nil {
				t.Error(err)
				return
			}
			if again, err := p.SaveJSON(); err != nil || path != again {
				t.Error(again, err)
			}
		}()
	}
	wg.Wait()
	late := sample(dir, now.Add(75*time.Millisecond))
	late.spans[2].End = 0
	if _, err := late.SaveJSON(); err != nil {
		t.Fatal(err)
	}
	r, err := collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Runs) != count+1 || len(r.Spans) != 3*(count+1) {
		t.Fatal("lost or duplicated runs")
	}
	for i, m := range r.Runs {
		root := 3*i + 1
		if m.First != root || m.Count != 3 || r.Spans[root-1].Parent != 0 || r.Spans[root].Parent != root || r.Spans[root+1].Parent != root || r.Spans[root].ID != root+1 {
			t.Fatal(m)
		}
	}
	if r.Runs[count].Offset != 75 || r.Spans[count*3+1].Start != 80 || r.Spans[count*3+2].End != 0 {
		t.Fatal("incorrect time origin")
	}
	dst, err := Merge(MergeConfig{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Merge(MergeConfig{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(first, again) {
		t.Fatal("unstable repeated merge", err)
	}
}

func TestBadSession(t *testing.T) {
	dir := t.TempDir()
	c := MergeConfig{Dir: dir}
	if _, err := Merge(c); err == nil {
		t.Fatal("expected empty session error")
	}
	path, err := sample(dir, time.Now()).SaveJSON()
	if err != nil {
		t.Fatal(err)
	}
	dst, err := Merge(c)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{duplicate, []byte("{")} {
		if err := os.WriteFile(filepath.Join(dir, "extra.eino.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Merge(c); err == nil {
			t.Fatal("expected invalid fragment error")
		}
		after, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(original, after) {
			t.Fatal("previous output lost", err)
		}
	}
}
