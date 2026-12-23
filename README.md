# Eino Profiler

Eino Profiler records Go agents built with Eino ADK. Open a standalone HTML report to inspect agent, model, and tool calls, track context growth, and see concurrent requests and token usage.

![TripPlanner timeline showing flight and hotel results and the assistant’s final answer](examples/screenshots/timeline.png)

## Inspect a model call

Download the [TripPlanner report](examples/reports/trace.html) and open it in a browser. Select call **#17** in **Timeline** to see how the assistant combined the flight and hotel quotes. **Details** shows the latest input and the model’s response. When several tools return results together, each gets its own card.

Agent and model responses render Markdown locally, including tables, lists and code blocks. Switch from **Rendered** to **Raw** to see the original text and line breaks. Expand **Metadata** for usage and other response fields. The report displays raw HTML as text and does not load remote images.

Select **Earlier messages** and scroll up to read the preceding messages. Each click adds up to five messages above your current position. Try the [long trace](examples/reports/long-trace.html) to explore a longer conversation. The **JSON** tab shows the complete input and output for the selected call.

## Install

Requires Go 1.23 or later.

```sh
go get github.com/vedirat/einoprof@latest
```

## Profile an agent

Create one profiler per run and pass it to your Eino ADK runner. This example saves a report even when an agent returns an error.

```go
import (
    "context"
    "errors"

    "github.com/cloudwego/eino/adk"
    "github.com/vedirat/einoprof"
)

func profile(ctx context.Context, runner *adk.Runner, prompt string) error {
    p := einoprof.Start(einoprof.Config{Dir: "./reports", RunName: "Paris"})
    it := runner.Query(ctx, prompt, adk.WithCallbacks(p))
    var runErr error
    for ev, ok := it.Next(); ok; ev, ok = it.Next() {
        if ev.Err != nil {
            runErr = errors.Join(runErr, ev.Err)
        }
        // Handle the agent event here.
    }
    return errors.Join(runErr, p.Save())
}
```

By default, the profiler saves the report in the working directory and uses the run’s start date and time as the filename. Set `Dir` and `Filename` to override these defaults. For streaming runs, drain all streams before saving.

## Combine runs from multiple processes

Set `Dir` to a shared directory such as `./reports`. Give each run an optional `RunName`. After consuming all events, call `_, err := p.SaveJSON()` instead of `p.Save()` and check the error.

Merge the `*.eino.json` files in that directory with a single command.

```sh
go run github.com/vedirat/einoprof/cmd/einoprof@latest merge -o session.html ./reports
```

If you already have the CLI on your `PATH`, use `einoprof merge -o session.html ./reports`. Omit `-o session.html` to use the default filename, `report.html`.

Open `reports/session.html` or the [example session](examples/reports/session.html) and select **All runs** for session totals or choose an individual run. **Concurrency** shows how many model calls overlapped. **Input** already includes **Cached** tokens.

![Concurrent model requests and the calls active at the first peak](examples/screenshots/concurrency.png)

## Trace storage and export

HTML reports and version 2 JSON fragments store identical model input messages and shared conversation prefixes once per run. Each call retains the exact context it received, even if a later call replaces earlier messages with a summary.

The merge command reads both version 1 and version 2 fragments. The **JSON** button in the report header exports the full input for each call, so the download can be larger than the saved trace.

<details>
<summary>Reading version 2 fragments programmatically</summary>

If a span has a `History` ID, start at `Nodes[History - 1]`. Read each node’s message from `Messages[node.Message - 1]` and follow `Prev` until it reaches zero. Reverse the collected messages to restore chronological order. For spans without `History`, read `Input` directly.

</details>

**Review HTML and JSON files before sharing them.** They contain unredacted prompts, responses, and tool arguments.

## License

Eino Profiler is available under the [MIT License](LICENSE).

The bundled [fonts](web/fonts/) and [markdown-it](web/assets/markdown-it.min.js) retain their respective licenses.
