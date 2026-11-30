package sweep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func Run(ctx context.Context, cfg Config) (batch Batch, err error) {
	defer func() {
		raw, _ := json.Marshal(redactValue(batch, cfg))
		json.Unmarshal(raw, &batch)
	}()
	batch = Batch{SchemaVersion: 1, ID: newID(), Status: "running", StartedAt: time.Now().UTC(), Selections: cfg.Connections, Repositories: []Outcome{}, DiscoveryComplete: true}
	version, err := scannerIdentity(cfg.Deplens)
	if err != nil {
		return batch, err
	}
	lock, canonical, err := lockResults(cfg.ResultsDir)
	if err != nil {
		return batch, err
	}
	defer lock.Close()
	cfg.ResultsDir = canonical
	work, owner, err := prepareWorkspace(cfg, batch.ID)
	if err != nil {
		return batch, err
	}
	defer removeWorkspace(work)
	ctx = context.WithValue(ctx, workOwnerKey{}, owner)
	stage, err := prepareStaging(cfg, owner)
	if err != nil {
		return batch, err
	}
	defer os.RemoveAll(stage)
	askpass, err := writeAskpass(work)
	if err != nil {
		return batch, errors.New("cannot prepare Git authentication")
	}
	if err = saveBatch(cfg, &batch); err != nil {
		return batch, err
	}
	defer func() {
		if batch.Status == "running" {
			batch.Status = "incomplete"
			batch.CompletedAt = time.Now().UTC()
			if saveErr := saveBatch(cfg, &batch); err == nil {
				err = saveErr
			}
		}
	}()
	for _, c := range cfg.Connections {
		cfg.progress("%s: discovering %s repositories", c.Name, c.Provider)
		// Discovery feeds the workers while it runs, so the first clones do not wait
		// for the whole walk. The coordinator drains repos until discovery closes it.
		repos := make(chan Repository, 256)
		var failures []Outcome
		// Summaries saved while discovery runs must not claim a complete discovery.
		discovered := batch.DiscoveryComplete
		batch.DiscoveryComplete = false
		go func() {
			defer close(repos)
			if c.Provider == "github" {
				var found []Repository
				found, failures = discoverGitHub(ctx, c, cfg)
				cfg.progress("%s: discovery finished (selected: %d, errors: %d)", c.Name, len(found), len(failures))
				for _, repo := range found {
					repos <- repo
				}
				return
			}
			failures = discoverGitLab(ctx, c, func(group string) {
				fmt.Fprintf(os.Stderr, "GitLab connection %q group %q: switching to explicit subgroup walking after repeated HTTP 500\n", redactValue(c.Name, cfg), redactValue(group, cfg))
			}, func(repo Repository) { repos <- repo })
		}()
		processErr := processRepositories(ctx, cfg, c, repos, version, work, askpass, &batch)
		// processRepositories returns only after repos is closed, so failures is final.
		batch.DiscoveryComplete = discovered && len(failures) == 0
		if len(failures) > 0 {
			for _, result := range failures {
				batch.Repositories = append(batch.Repositories, result)
				cfg.logOutcome(len(batch.Repositories), result)
			}
			if err = saveBatch(cfg, &batch); err != nil {
				return batch, err
			}
		}
		if err = processErr; err != nil {
			return batch, err
		}
	}
	batch.CompletedAt = time.Now().UTC()
	batch.Status = "complete"
	if !batch.DiscoveryComplete || batch.Counts["failed"] > 0 || batch.Counts["unprocessed"] > 0 || batch.ReviewCounts["failed"] > 0 {
		batch.Status = "incomplete"
	}
	if err = saveBatch(cfg, &batch); err != nil {
		return batch, err
	}
	cfg.progress("Batch %s: %s. Outcomes: %d. Summary: %s", batch.ID, batch.Status, len(batch.Repositories), filepath.Join(cfg.ResultsDir, "batches", batch.ID+".json"))
	if batch.Status == "incomplete" {
		return batch, errors.New("batch is incomplete; see saved repository outcomes")
	}
	return batch, nil
}

const batchSaveInterval = 10 * time.Second

// The coordinator owns batch mutation and starts new work only after a completed
// attempt has persisted its result and removed its checkout. It always receives
// from repos until the channel is closed, so discovery never blocks on workers.
func processRepositories(ctx context.Context, cfg Config, c Connection, repos <-chan Repository, version, work, askpass string, batch *Batch) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type completion struct {
		outcome Outcome
		err     error
	}
	completed := make(chan completion, cfg.Workers)
	var queue []Repository
	open, active := true, 0
	var failure error
	var pending *preparedWork
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	// Rewriting the whole summary costs time proportional to its size, so saving it
	// after every outcome makes a large sweep quadratic. Attempts and latest
	// references are saved immediately; the summary is saved when an outcome
	// arrives at least one interval after the last save, and always before returning.
	var saved time.Time
	persist := func() {
		if time.Since(saved) < batchSaveInterval {
			return
		}
		saved = time.Now()
		if err := saveBatch(cfg, batch); err != nil && failure == nil {
			failure = err
			cancel()
		}
	}
	record := func(result Outcome) {
		batch.Repositories = append(batch.Repositories, result)
		cfg.logOutcome(len(batch.Repositories), result)
		persist()
	}
	for open || len(queue) > 0 || active > 0 {
		if ctx.Err() != nil && len(queue) > 0 {
			for i, repo := range queue {
				item := preparedWork{result: Outcome{Repository: repo}}
				if i == 0 && pending != nil {
					item = *pending
				}
				batch.Repositories = append(batch.Repositories, item.blocked(true, ""))
			}
			queue = queue[:0]
			pending = nil
			if failure == nil {
				failure = errors.New("batch canceled")
			}
		}
		for len(queue) > 0 && active < cfg.Workers && ctx.Err() == nil {
			if pending == nil {
				item := prepareWork(cfg, queue[0], version)
				pending = &item
			}
			if pending.kind == finishedWork {
				queue = queue[1:]
				record(pending.result)
				pending = nil
				continue
			}
			available, spaceErr := cloneSpaceAvailable(work, *cfg.MinFreeBytes)
			if spaceErr == nil && !available && active > 0 {
				break
			}
			if spaceErr != nil || !available {
				message := "insufficient free space for temporary checkout; repository was not started"
				if spaceErr != nil {
					message = spaceErr.Error()
				}
				queue = queue[1:]
				record(pending.blocked(false, message))
				pending = nil
				continue
			}
			queue = queue[1:]
			active++
			item := *pending
			pending = nil
			go func() {
				outcome, err := item.run(ctx, cfg, c, version, work, askpass)
				completed <- completion{outcome, err}
			}()
		}
		if !open && active == 0 {
			continue
		}
		incoming := repos
		if !open {
			incoming = nil
		}
		select {
		case <-heartbeat.C:
			cfg.progress("%s: %d finished in batch, %d active, %d queued", c.Name, len(batch.Repositories), active, len(queue))
		case repo, ok := <-incoming:
			if !ok {
				open = false
				continue
			}
			queue = append(queue, repo)
		case result := <-completed:
			active--
			if result.err != nil && failure == nil {
				failure = result.err
				cancel()
			}
			record(result.outcome)
		}
	}
	if err := saveBatch(cfg, batch); err != nil && failure == nil {
		failure = err
	}
	return failure
}

func (cfg Config) progress(format string, args ...any) {
	message := redactValue(fmt.Sprintf(format, args...), cfg).(string)
	quoted := strconv.QuoteToGraphic(message)
	fmt.Fprintln(os.Stderr, quoted[1:len(quoted)-1])
}

func (cfg Config) logOutcome(finished int, result Outcome) {
	status := result.Outcome
	if result.Error != "" {
		status += " (" + result.Error + ")"
	}
	if result.Review != nil {
		status += ", review " + result.Review.Status
		if result.Review.Error != "" {
			status += " (" + result.Review.Error + ")"
		}
	}
	cfg.progress("[%d finished] %s: %s: %s", finished, result.Connection, result.Path, status)
}

func redactValue(value any, cfg Config) any {
	// Decode typed metadata too so every persisted string uses the same redaction.
	raw, _ := json.Marshal(value)
	var decoded any
	json.Unmarshal(raw, &decoded)
	var redact func(any) any
	redact = func(v any) any {
		switch item := v.(type) {
		case string:
			for _, c := range cfg.Connections {
				if c.token != "" {
					item = strings.ReplaceAll(item, c.token, "[REDACTED]")
				}
			}
			return item
		case []any:
			for i, x := range item {
				item[i] = redact(x)
			}
		case map[string]any:
			result := make(map[string]any, len(item))
			for k, x := range item {
				result[redact(k).(string)] = redact(x)
			}
			return result
		}
		return v
	}
	return redact(decoded)
}
