package einoprof

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const fragmentSuffix = ".eino.json"

type runInfo struct {
	RunID, Name  string
	Started      time.Time
	Offset       float64
	First, Count int
}
type fragment struct {
	history
	Version int
	Run     runInfo
	Spans   []*span
}
type report struct {
	history
	Started time.Time
	Spans   []*span
	Runs    []runInfo `json:",omitempty"`
	Session string    `json:",omitempty"`
}

// SaveJSON publishes a complete run in Config.Dir for Merge. Repeating it on
// the same recorder replaces that fragment. Use one profiler per invocation.
func (p *Profiler) SaveJSON() (string, error) {
	p.pending.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.spans) == 0 {
		return "", errors.New("einoprof: empty run")
	}
	if p.runID == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return "", err
		}
		p.runID = fmt.Sprintf("%x", id)
	}
	meta := runInfo{RunID: p.runID, Name: p.config.RunName, Started: p.start}
	path := filepath.Join(p.config.Dir, p.start.Format("2006-01-02_15-04-05")+"-"+p.runID+fragmentSuffix)
	b, err := json.Marshal(fragment{Version: 2, Run: meta, Spans: p.spans, history: p.store.history})
	if err != nil {
		return "", err
	}
	return path, publish(path, b)
}

// Place the temporary file on the same filesystem so a concurrent merge
// never sees partially written JSON.
func publish(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".einoprof-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// MergeConfig selects a session directory and the output HTML filename.
type MergeConfig struct{ Dir, Filename string }

// Merge builds a self-contained HTML report from all *.eino.json files in
// one directory. Each fragment has a separate ID namespace and time origin.
func Merge(c MergeConfig) (string, error) {
	if c.Dir == "" {
		c.Dir = "."
	}
	if c.Filename == "" {
		c.Filename = "report.html"
	}
	if filepath.Base(c.Filename) != c.Filename || !strings.EqualFold(filepath.Ext(c.Filename), ".html") {
		return "", errors.New("einoprof: expected an HTML filename without directories")
	}
	r, err := collect(c.Dir)
	if err != nil {
		return "", err
	}
	b, err := renderHTML(r)
	if err != nil {
		return "", err
	}
	path := filepath.Join(c.Dir, c.Filename)
	return path, publish(path, b)
}

func collect(dir string) (report, error) {
	var r report
	files, err := os.ReadDir(dir)
	if err != nil {
		return r, err
	}
	var runs []fragment
	seen := map[string]bool{}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), fragmentSuffix) || !file.Type().IsRegular() {
			continue
		}
		path := filepath.Join(dir, file.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			return r, err
		}
		var f fragment
		if err = json.Unmarshal(b, &f); err != nil {
			return r, fmt.Errorf("%s: %w", path, err)
		}
		if (f.Version != 1 && f.Version != 2) || f.Run.RunID == "" || f.Run.Started.IsZero() || len(f.Spans) == 0 {
			return r, fmt.Errorf("%s: invalid or unsupported trace", path)
		}
		if seen[f.Run.RunID] {
			return r, fmt.Errorf("%s: duplicate run ID %q", path, f.Run.RunID)
		}
		seen[f.Run.RunID] = true
		for i, s := range f.Spans {
			if s == nil || s.ID != i+1 || s.Parent < 0 || s.Parent >= s.ID || s.Start < 0 || (s.End != 0 && s.End < s.Start) || (s.Kind != "Agent" && s.Kind != "ChatModel" && s.Kind != "Tool") {
				return r, fmt.Errorf("%s: invalid span %d", path, i+1)
			}
		}
		if err := f.validateHistory(); err != nil {
			return r, fmt.Errorf("%s: %w", path, err)
		}
		runs = append(runs, f)
	}
	if len(runs) == 0 {
		return r, fmt.Errorf("einoprof: no *%s files in %s", fragmentSuffix, dir)
	}
	sort.Slice(runs, func(i, j int) bool {
		a, b := runs[i].Run, runs[j].Run
		if a.Started.Equal(b.Started) {
			return a.RunID < b.RunID
		}
		return a.Started.Before(b.Started)
	})
	r.Started = runs[0].Run.Started
	abs, err := filepath.Abs(dir)
	if err != nil {
		return r, err
	}
	r.Session = filepath.Base(abs)
	for _, f := range runs {
		r.appendHistory(f)
		m := f.Run
		base := len(r.Spans)
		m.First, m.Count = base+1, len(f.Spans)
		m.Offset = float64(m.Started.Sub(r.Started)) / float64(time.Millisecond)
		for _, s := range f.Spans {
			s.ID += base
			if s.Parent != 0 {
				s.Parent += base
			}
			s.Start += m.Offset
			if s.End != 0 {
				s.End += m.Offset
			}
			r.Spans = append(r.Spans, s)
		}
		r.Runs = append(r.Runs, m)
	}
	return r, nil
}
