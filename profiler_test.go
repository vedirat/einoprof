package einoprof

import (
	"context"
	"errors"
	cb "github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStreamAndError(t *testing.T) {
	p := Start()
	file := filepath.Join(t.TempDir(), "trace.html")
	if p.Save(file) == nil {
		t.Fatal("expected empty trace error")
	}
	info := &cb.RunInfo{Component: "ChatModel"}
	ctx := p.OnStart(context.Background(), info, []*schema.Message{schema.UserMessage("</script><script>bad()")})
	p.OnEndWithStreamOutput(ctx, info, schema.StreamReaderFromArray([]cb.CallbackOutput{schema.AssistantMessage("hello ", nil), schema.AssistantMessage("world", nil)}))
	tool := &cb.RunInfo{Component: "Tool", Name: "test"}
	p.OnError(p.OnStart(context.Background(), tool, "{}"), tool, errors.New("tool failed"))
	if err := p.Save(file); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(html), "</script><script>bad()") || !strings.Contains(string(p.spans[0].Output), "hello world") || p.spans[1].Error != "tool failed" {
		t.Fatal("invalid trace")
	}
}

func TestReportDirectory(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(cwd)
	const base = "trace-2025-02-03_04-05-06"
	recorder := func(c ...Config) *Profiler {
		p := Start(c...)
		p.start = time.Date(2025, 2, 3, 4, 5, 6, 0, time.Local)
		p.spans = []*span{{ID: 1, Kind: "Agent", Name: "Test", End: 1}}
		return p
	}
	if err := recorder().Save(); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(base + ".html")
	if err != nil || len(first) == 0 {
		t.Fatal("missing default report", err)
	}
	path, err := recorder(Config{}).SaveAuto()
	if err != nil || path != base+"-1.html" {
		t.Fatal(path, err)
	}
	dir := filepath.Join("out", "nested")
	p := recorder(Config{Dir: dir})
	if err := p.Save("custom.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "custom.html")); err != nil {
		t.Fatal(err)
	}
	if err := recorder(Config{Dir: base + ".html"}).Save(); err == nil {
		t.Fatal("expected file as directory to fail")
	}
}

func TestConcurrentAutoSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	const count = 8
	var wg sync.WaitGroup
	for range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := Start(Config{Dir: dir})
			p.start = time.Unix(123456, 0)
			p.spans = []*span{{ID: 1, Kind: "Agent", Name: "Test", End: 1}}
			if err := p.Save(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != count {
		t.Fatalf("found %d reports, err=%v", len(files), err)
	}
}

func TestConfiguredFilename(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	record := func(name string) *Profiler {
		p := Start(Config{Dir: dir, Filename: name})
		info := &cb.RunInfo{Component: "Tool", Name: "test"}
		p.OnEnd(p.OnStart(context.Background(), info, "{}"), info, "done")
		return p
	}
	if err := record("my-run").Save(); err != nil {
		t.Fatal(err)
	}
	p := record("my-run.html")
	if path, err := p.SaveAuto(); err != nil || path != filepath.Join(dir, "my-run-1.html") {
		t.Fatal(path, err)
	}
	if err := p.Save("override.html"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"my-run.html", "my-run-1.html", "override.html"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"..", ".", "../outside.html", "sub/report.html", filepath.Join(dir, "absolute.html")} {
		if record(name).Save() == nil {
			t.Fatalf("unexpectedly accepted %q", name)
		}
	}
}

func TestCacheReadsIncludedInPrompt(t *testing.T) {
	msg := schema.AssistantMessage("ok", nil)
	msg.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{
		PromptTokens: 100, CompletionTokens: 10, PromptTokenDetails: schema.PromptTokenDetails{CachedTokens: 60, CacheWriteTokens: 20},
	}}
	for _, v := range []cb.CallbackOutput{
		msg,
		&model.CallbackOutput{TokenUsage: &model.TokenUsage{PromptTokens: 100, CompletionTokens: 10, PromptTokenDetails: model.PromptTokenDetails{CachedTokens: 60}}},
		&model.CallbackOutput{Message: msg, TokenUsage: &model.TokenUsage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110}},
	} {
		s := span{Kind: "ChatModel"}
		s.result(v)
		if s.Cached != 60 || s.Tokens != 110 || s.Prompt != 100 || s.Completion != 10 {
			t.Fatalf("unexpected usage %+v", s)
		}
	}
}

func TestSpikeReasoningFromCallback(t *testing.T) {
	s := span{Kind: "ChatModel"}
	s.result(&model.CallbackOutput{TokenUsage: &model.TokenUsage{
		PromptTokens: 21770, CompletionTokens: 11460,
		CompletionTokensDetails: model.CompletionTokensDetails{ReasoningTokens: 11095},
	}})
	if s.Reasoning != 11095 || s.Completion != 11460 || s.Tokens != 33230 {
		t.Fatalf("unexpected usage %+v", s)
	}
}
