# Eino Profiler

Eino Profiler records Go agents built with Eino ADK. Open a standalone HTML report to inspect agent, model, and tool calls, track context growth, and see concurrent requests and token usage.

![Call timeline and details for the selected event](examples/screenshots/timeline.png)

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

Open `reports/session.html` and select **All runs** for session totals or choose an individual run. **Concurrency** shows how many model calls overlapped. **Input** already includes **Cached** tokens.

![Concurrent model requests and the calls active at the first peak](examples/screenshots/concurrency.png)

**Review HTML and JSON files before sharing them.** They contain unredacted prompts, responses, and tool arguments.
