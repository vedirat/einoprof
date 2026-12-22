package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/vedirat/einoprof"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

type script struct {
	steps []*schema.Message
	delay int
}

func (s script) GetType() string                                                  { return "MockModel" }
func (s script) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return s, nil }
func (s script) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, fmt.Errorf("demo uses Generate")
}
func (s script) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	n := 0
	for _, m := range in {
		if m.Role == schema.Assistant {
			n++
		}
	}
	if n >= len(s.steps) {
		return nil, fmt.Errorf("unexpected round %d", n)
	}
	if s.delay > 0 {
		time.Sleep(time.Duration(s.delay+80*n) * time.Millisecond)
	}
	msg := s.steps[n]
	if msg.ResponseMeta == nil {
		msg.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{
			PromptTokens: 112 + 64*n, CompletionTokens: 48, TotalTokens: 160 + 64*n,
			PromptTokenDetails: schema.PromptTokenDetails{CachedTokens: 64 * n},
		}}
	}
	return msg, nil
}
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func call(id, name, args string) schema.ToolCall {
	return schema.ToolCall{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}
}
func ask(calls ...schema.ToolCall) *schema.Message { return schema.AssistantMessage("", calls) }
func done(text string) *schema.Message             { return schema.AssistantMessage(text, nil) }

type search struct {
	City string `json:"city"`
	Date string `json:"date"`
}

func lookup(name string, ms int, prices map[string]int) tool.BaseTool {
	return must(utils.InferTool(name, "Find a quote in EUR", func(ctx context.Context, q search) (map[string]any, error) {
		time.Sleep(time.Duration(ms) * time.Millisecond)
		return map[string]any{"city": q.City, "date": q.Date, "price": prices[q.Date], "currency": "EUR", "available": true}, nil
	}))
}
func agent(ctx context.Context, name string, m script, tools ...tool.BaseTool) adk.Agent {
	return must(adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Name: name, Description: name, Model: m, MaxIterations: len(m.steps) + 1, ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools}}}))
}
func run(p *einoprof.Profiler, city string) error {
	ctx := context.Background()
	first := string(must(json.Marshal(search{city, "2027-05-12"})))
	second := string(must(json.Marshal(search{city, "2027-05-13"})))
	flights := agent(ctx, "FlightAgent", script{[]*schema.Message{
		ask(call("f1", "search_flights", first)), ask(call("f2", "search_flights", second)), done("May 13 · €145")}, 245},
		lookup("search_flights", 420, map[string]int{"2027-05-12": 210, "2027-05-13": 145}))
	hotels := agent(ctx, "HotelAgent", script{[]*schema.Message{
		ask(call("h1", "search_hotels", first)), ask(call("h2", "search_hotels", second)), done("May 13 · €100")}, 185},
		lookup("search_hotels", 285, map[string]int{"2027-05-12": 125, "2027-05-13": 100}))
	root := agent(ctx, "TripPlanner", script{[]*schema.Message{
		ask(call("a1", "FlightAgent", string(must(json.Marshal(map[string]string{"request": "Compare flights to " + city + " on May 12 and 13."})))), call("a2", "HotelAgent", string(must(json.Marshal(map[string]string{"request": "Compare rooms in " + city + " on May 12 and 13."}))))),
		done("May 13 is the better deal. Flight €145 and hotel €100, total €245.")}, 360}, adk.NewAgentTool(ctx, flights), adk.NewAgentTool(ctx, hotels))
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: root})
	iter := runner.Query(ctx, "Find the cheaper date for a night in "+city+", May 12 or 13, 2027.", adk.WithCallbacks(p))
	var runErr error
	for e, ok := iter.Next(); ok; e, ok = iter.Next() {
		if e.Err != nil {
			runErr = e.Err
		}
	}
	return runErr
}
func main() {
	dir := flag.String("dir", "", "Report directory (default: working directory)")
	filename := flag.String("filename", "", "Report filename (default: timestamp)")
	fragment := flag.Bool("json", false, "Save a JSON fragment for einoprof merge")
	city := flag.String("city", "Lisbon", "Destination and run label")
	flag.Parse()
	p := einoprof.Start(einoprof.Config{Dir: *dir, Filename: *filename, RunName: *city})
	err := run(p, *city)
	save := p.SaveAuto
	if *fragment {
		save = p.SaveJSON
	}
	path, saveErr := save()
	if saveErr != nil {
		log.Fatal(saveErr)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Saved", path)
}
