// Package einoprof records a single Eino ADK run for offline inspection.
package einoprof

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
	cb "github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

//go:embed web/report.html
var template []byte

//go:embed web/vendor/markdown-it.min.js
var markdownJS []byte

//go:embed web/fonts/inter-latin-wght-normal.woff2
var latin []byte

//go:embed web/fonts/inter-cyrillic-wght-normal.woff2
var cyr []byte

//go:embed web/fonts/mono.woff2
var mono []byte

//go:embed web/fonts/LICENSE-mono
var monoLicense []byte

//go:embed web/fonts/LICENSE
var license []byte

type span struct {
	ID, Parent                 int
	Kind, Name, Type, CallID   string
	Start, End                 float64
	Input, Output              json.RawMessage
	History                    int `json:",omitempty"`
	Error                      string
	Prompt, Completion, Tokens int
	Cached                     int `json:",omitempty"`
	Reasoning                  int `json:",omitempty"`
}

// Config controls report output. The zero value uses the working directory.
type Config struct {
	Dir string
	// Filename is a base name without directories. Defaults to the start timestamp.
	// A missing extension defaults to .html.
	Filename string
	// RunName is an optional task label for multi-run reports.
	RunName string
}

// Profiler is a per-run callback handler. Use a separate instance for each query.
type Profiler struct {
	config  Config
	runID   string
	mu      sync.Mutex
	pending sync.WaitGroup
	start   time.Time
	spans   []*span
	store   historyStore
}

// Start creates a recorder. Pass it to adk.WithCallbacks.
// If multiple configs are supplied, the last one wins.
func Start(config ...Config) *Profiler {
	p := &Profiler{}
	if len(config) > 0 {
		p.config = config[len(config)-1]
	}
	return p
}

var _ cb.Handler = (*Profiler)(nil)

func (*Profiler) Needed(_ context.Context, info *cb.RunInfo, _ cb.CallbackTiming) bool {
	if info == nil {
		return false
	}
	switch info.Component {
	case adk.ComponentOfAgent, "ChatModel", "Tool":
		return true
	}
	return false
}

func freeze(v any) json.RawMessage {
	if s, ok := v.(string); ok && json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(err.Error())
	}
	return b
}

func (p *Profiler) OnStart(ctx context.Context, i *cb.RunInfo, v cb.CallbackInput) context.Context {
	if !p.Needed(ctx, i, 0) {
		return ctx
	}
	s := &span{Kind: string(i.Component), Name: i.Name, Type: i.Type}
	if s.Name == "" {
		s.Name = i.Type
	}
	if s.Name == "" {
		s.Name = s.Kind
	}
	// Each parallel child inherits its own parent through the callback context.
	if parent, ok := ctx.Value(p).(*span); ok {
		s.Parent = parent.ID
	}
	p.mu.Lock()
	if p.start.IsZero() {
		p.start = time.Now()
	}
	s.Start = p.elapsed()
	s.ID = len(p.spans) + 1
	p.spans = append(p.spans, s)
	p.mu.Unlock()
	switch s.Kind {
	case "Agent":
		if a := adk.ConvAgentCallbackInput(v); a != nil && a.Input != nil {
			v = a.Input.Messages
		}
	case "ChatModel":
		if m := model.ConvCallbackInput(v); m != nil {
			if m.Config != nil && m.Config.Model != "" {
				s.Name = m.Config.Model
			}
			if len(m.Messages) > 0 {
				p.recordMessages(s, m.Messages)
				return context.WithValue(ctx, p, s)
			}
			v = m.Messages
		}
	case "Tool":
		s.CallID = compose.GetToolCallID(ctx)
		if t := tool.ConvCallbackInput(v); t != nil {
			v = t.ArgumentsInJSON
		}
	}
	s.Input = freeze(v)
	return context.WithValue(ctx, p, s)
}

func (p *Profiler) elapsed() float64 { return float64(time.Since(p.start)) / float64(time.Millisecond) }

func (p *Profiler) current(ctx context.Context, i *cb.RunInfo) *span {
	s, _ := ctx.Value(p).(*span)
	if s == nil || i == nil || s.Kind != string(i.Component) {
		return nil
	}
	return s
}

func (s *span) result(v any) any {
	switch s.Kind {
	case "ChatModel":
		if m := model.ConvCallbackOutput(v); m != nil {
			if m.Config != nil && m.Config.Model != "" {
				s.Name = m.Config.Model
			}
			var usage *schema.TokenUsage
			if m.Message != nil && m.Message.ResponseMeta != nil {
				usage = m.Message.ResponseMeta.Usage
			}
			if u := m.TokenUsage; u != nil {
				s.Prompt, s.Completion, s.Tokens = u.PromptTokens, u.CompletionTokens, u.TotalTokens
				s.Cached = u.PromptTokenDetails.CachedTokens
				// Some adapters supply reasoning usage only on the callback.
				s.Reasoning = u.CompletionTokensDetails.ReasoningTokens
			} else if usage != nil {
				s.Prompt, s.Completion, s.Tokens = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
				s.Cached = usage.PromptTokenDetails.CachedTokens
			}
			// Some adapters only include cache details in the message.
			if s.Cached == 0 && usage != nil {
				s.Cached = usage.PromptTokenDetails.CachedTokens
			}
			if s.Tokens == 0 {
				s.Tokens = s.Prompt + s.Completion
			}
			return m.Message
		}
	case "Tool":
		if t := tool.ConvCallbackOutput(v); t != nil {
			if t.ToolOutput != nil {
				return t.ToolOutput
			}
			return t.Response
		}
	}
	return v
}

func (p *Profiler) OnEnd(ctx context.Context, i *cb.RunInfo, v cb.CallbackOutput) context.Context {
	s := p.current(ctx, i)
	if s == nil {
		return ctx
	}
	if a := adk.ConvAgentCallbackOutput(v); s.Kind == "Agent" && a != nil && a.Events != nil {
		p.pending.Add(1)
		go func() {
			defer p.pending.Done()
			for e, ok := a.Events.Next(); ok; e, ok = a.Events.Next() {
				if e == nil {
					continue
				}
				if e.Err != nil {
					s.Error = e.Err.Error()
				}
				if e.Output == nil {
					continue
				}
				if m := e.Output.MessageOutput; m != nil {
					msg, err := m.GetMessage()
					if err != nil {
						s.Error = err.Error()
					} else {
						s.Output = freeze(msg)
					}
				} else if e.Output.CustomizedOutput != nil {
					s.Output = freeze(e.Output.CustomizedOutput)
				}
			}
			s.End = p.elapsed()
		}()
	} else {
		s.End = p.elapsed()
		s.Output = freeze(s.result(v))
	}
	return ctx
}

func (p *Profiler) OnError(ctx context.Context, i *cb.RunInfo, err error) context.Context {
	if s := p.current(ctx, i); s != nil {
		s.End = p.elapsed()
		if err != nil {
			s.Error = err.Error()
		}
	}
	return ctx
}

func (p *Profiler) OnStartWithStreamInput(ctx context.Context, i *cb.RunInfo, r *schema.StreamReader[cb.CallbackInput]) context.Context {
	ctx = p.OnStart(ctx, i, nil)
	s := p.current(ctx, i)
	if s == nil {
		r.Close()
		return ctx
	}
	p.pending.Add(1)
	go func() {
		defer p.pending.Done()
		defer r.Close()
		var parts []json.RawMessage
		for {
			v, err := r.Recv()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					parts = append(parts, freeze(err.Error()))
				}
				break
			}
			parts = append(parts, freeze(v))
		}
		s.Input = freeze(parts)
	}()
	return ctx
}

func (p *Profiler) OnEndWithStreamOutput(ctx context.Context, i *cb.RunInfo, r *schema.StreamReader[cb.CallbackOutput]) context.Context {
	s := p.current(ctx, i)
	if s == nil {
		r.Close()
		return ctx
	}
	p.pending.Add(1)
	go func() {
		defer p.pending.Done()
		defer r.Close()
		var parts []json.RawMessage
		var msgs []*schema.Message
		for {
			v, err := r.Recv()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					s.Error = err.Error()
				}
				break
			}
			item := s.result(v)
			if m, ok := item.(*schema.Message); ok && m != nil {
				msgs = append(msgs, m)
			}
			parts = append(parts, freeze(item))
		}
		s.End = p.elapsed()
		s.Output = freeze(parts)
		if len(msgs) > 0 && len(msgs) == len(parts) {
			if msg, err := schema.ConcatMessages(msgs); err == nil {
				s.Output = freeze(msg)
			}
		}
	}()
	return ctx
}

// Save waits for callback readers. Call only after draining the runner iterator.
// Save() uses Config.Filename or the start time, avoiding collisions. An explicit path may overwrite
// an existing file. Relative paths are resolved under Config.Dir.
func (p *Profiler) Save(path ...string) error {
	if len(path) > 1 {
		return errors.New("einoprof: expected at most one report path")
	}
	if len(path) == 0 || path[0] == "" {
		_, err := p.SaveAuto()
		return err
	}
	html, err := p.render()
	if err != nil {
		return err
	}
	dst := path[0]
	if !filepath.IsAbs(dst) {
		dst = filepath.Join(p.config.Dir, dst)
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	return os.WriteFile(dst, html, 0600)
}

// SaveAuto is like Save() and also returns the actual path written.
func (p *Profiler) SaveAuto() (string, error) {
	html, err := p.render()
	if err != nil {
		return "", err
	}
	base, ext := p.config.Filename, ".html"
	if base == "" {
		base = "trace-" + p.start.Format("2006-01-02_15-04-05")
	} else if !filepath.IsLocal(base) || filepath.Base(base) != base || base == "." {
		return "", errors.New("einoprof: Filename must be a file name without directories; use Dir for the directory")
	} else if suffix := filepath.Ext(base); suffix != "" && suffix != base {
		base, ext = base[:len(base)-len(suffix)], suffix
	}
	if p.config.Dir != "" {
		if err = os.MkdirAll(p.config.Dir, 0700); err != nil {
			return "", err
		}
	}
	for n := 0; ; n++ {
		name := base
		if n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		dst := filepath.Join(p.config.Dir, name+ext)
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, writeErr := f.Write(html)
		if err = errors.Join(writeErr, f.Close()); err != nil {
			os.Remove(dst)
			return "", err
		}
		return dst, nil
	}
}

func (p *Profiler) render() ([]byte, error) {
	p.pending.Wait()
	if len(p.spans) == 0 {
		return nil, errors.New("einoprof: no agent, model or tool calls recorded")
	}
	return renderHTML(report{Started: p.start, Spans: p.spans, history: p.store.history})
}

func renderHTML(r report) ([]byte, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	html := bytes.Replace(template, []byte("FONT_LATIN"), []byte(base64.StdEncoding.EncodeToString(latin)), 1)
	html = bytes.Replace(html, []byte("FONT_CYR"), []byte(base64.StdEncoding.EncodeToString(cyr)), 1)
	html = bytes.Replace(html, []byte("FONT_MONO"), []byte(base64.StdEncoding.EncodeToString(mono)), 1)
	html = bytes.Replace(html, []byte("/* MARKDOWN_IT */"), markdownJS, 1)
	html = append(html, []byte("<!--"+string(license)+"\n"+string(monoLicense)+"-->")...)
	return bytes.Replace(html, []byte("TRACE_DATA"), data, 1), nil
}
