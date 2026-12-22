package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/vedirat/einoprof"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

// Exercise concurrent agents that repeatedly use a tool with the same name.
func TestManyRounds(t *testing.T) {
	const rounds = 30
	ctx := context.Background()
	child := func(name string) adk.Agent {
		var steps []*schema.Message
		for i := range rounds {
			args := fmt.Sprintf(`{"city":"Lisbon","date":"2027-05-%02d"}`, i+1)
			if name == "A" && i == 13 {
				args = `{"city":"Lisbon","date":"2027-05-14","include_listings":true}`
			}
			steps = append(steps, ask(call(fmt.Sprintf("%s-%d", name, i), "lookup", args)))
		}
		steps = append(steps, done("ok"))
		// Simulate a single large increase in A. B keeps the same steady growth.
		if name == "A" {
			for i := 14; i < len(steps); i++ {
				input := 112 + 64*i + 8192
				steps[i].ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: input, CompletionTokens: 48, TotalTokens: input + 48}}
			}
		}
		type query struct {
			City     string `json:"city"`
			Date     string `json:"date"`
			Listings bool   `json:"include_listings,omitempty"`
		}
		tool := must(utils.InferTool("lookup", "Find hotel prices", func(_ context.Context, q query) (map[string]any, error) {
			response := map[string]any{"city": q.City, "date": q.Date, "currency": "EUR", "min_price": 90}
			if q.Listings {
				listings := make([]map[string]any, 256)
				for i := range listings {
					listings[i] = map[string]any{"hotel": fmt.Sprintf("Hotel %03d", i+1), "nightly_rate": 90 + i, "available": true, "room": "Standard double"}
				}
				response["count"] = len(listings)
				response["listings"] = listings
			}
			return response, nil
		}))
		return agent(ctx, name, script{steps: steps}, tool)
	}
	root := agent(ctx, "Root", script{steps: []*schema.Message{
		ask(call("a", "A", `{"request":"test"}`), call("b", "B", `{"request":"test"}`)), done("complete"),
	}}, adk.NewAgentTool(ctx, child("A")), adk.NewAgentTool(ctx, child("B")))
	p := einoprof.Start()
	iter := adk.NewRunner(ctx, adk.RunnerConfig{Agent: root}).Query(ctx, "test", adk.WithCallbacks(p))
	for e, ok := iter.Next(); ok; e, ok = iter.Next() {
		if e.Err != nil {
			t.Error(e.Err)
		}
	}
	file := filepath.Join(t.TempDir(), "long.html")
	if err := p.Save(file); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := bytes.Cut(html, []byte(`id="data">`))
	if !ok {
		t.Fatal("missing data")
	}
	payload, _, _ := bytes.Cut(after, []byte("</script>"))
	var d struct {
		Spans []struct {
			ID, Parent         int
			Name, Kind, CallID string
			Start, End         float64
		}
	}
	if err = json.Unmarshal(payload, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Spans) != 4*rounds+9 {
		t.Fatalf("span count %d", len(d.Spans))
	}
	count := map[string]int{}
	for i, s := range d.Spans {
		if s.ID != i+1 || s.Parent >= s.ID || s.End < s.Start {
			t.Fatal(s)
		}
		if s.Name != "lookup" {
			continue
		}
		parent := d.Spans[s.Parent-1]
		if parent.Kind != "Agent" || s.CallID != fmt.Sprintf("%s-%d", parent.Name, count[parent.Name]) {
			t.Fatal(parent, s)
		}
		count[parent.Name]++
	}
	if count["A"] != rounds || count["B"] != rounds {
		t.Fatal(count)
	}
	if dst := os.Getenv("EINOPROF_TEST_HTML"); dst != "" {
		if err := os.WriteFile(dst, html, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
