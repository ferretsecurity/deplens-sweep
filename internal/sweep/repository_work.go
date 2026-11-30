package sweep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type workKind uint8

const (
	freshAttempt workKind = iota
	savedReviewRetry
	finishedWork
)

// preparedWork keeps reuse and review decisions out of the Batch coordinator.
// Only fresh attempts carry a fingerprint; saved review retries carry their inventory.
type preparedWork struct {
	kind        workKind
	result      Outcome
	fingerprint string
}

func prepareWork(cfg Config, repo Repository, version string) preparedWork {
	item := preparedWork{result: Outcome{Repository: repo}}
	if repo.Empty {
		item.kind = finishedWork
		item.result.Outcome = "empty"
		item.result.CheckedAt = time.Now().UTC()
		return item
	}
	fingerprint, reused, ok, err := prepareRepository(cfg, repo, version)
	if err != nil {
		item.kind = finishedWork
		item.result.CheckedAt = time.Now().UTC()
		item.result.Outcome = "failed"
		item.result.Error = err.Error()
		return item
	}
	if !ok {
		item.fingerprint = fingerprint
		return item
	}
	item.result = reused
	item.kind = finishedWork
	if cfg.Review {
		if review, valid := reusableReview(cfg, reused); valid {
			item.result.Review = &review
		} else {
			item.kind = savedReviewRetry
		}
	}
	return item
}

func (item preparedWork) blocked(canceled bool, message string) Outcome {
	result := item.result
	if item.kind == savedReviewRetry {
		if canceled {
			message = "batch canceled before review started"
		}
		result.Review = &ReviewOutcome{Status: "failed", Error: message}
	} else {
		if canceled {
			message = "batch canceled before attempt started"
		}
		result.CheckedAt = time.Now().UTC()
		result.Outcome = "unprocessed"
		result.Error = message
	}
	return result
}

// run owns the checkout and its single timeout budget until cleanup completes.
// A completion can release a worker slot only after run returns.
func (item preparedWork) run(ctx context.Context, cfg Config, c Connection, version, work, askpass string) (Outcome, error) {
	if item.kind == freshAttempt {
		item.result.CheckedAt = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	checkout := filepath.Join(work, "checkout-"+newID())
	suffix := ""
	if item.kind == savedReviewRetry {
		suffix = " for review of saved scan"
	}
	cfg.progress("%s: cloning %s%s", c.Name, item.result.Path, suffix)
	acquisitionErr := acquire(ctx, c, item.result.Repository, checkout, askpass)
	result := item.result
	if item.kind == freshAttempt {
		var needsReview bool
		var err error
		result, needsReview, err = item.processAttempt(ctx, cfg, c, version, checkout, acquisitionErr)
		if needsReview {
			defer os.RemoveAll(checkout)
		}
		if err != nil || !needsReview {
			return result, err
		}
	} else if acquisitionErr != nil {
		result.Review = &ReviewOutcome{Status: "failed", Error: acquisitionErr.Error()}
	}
	if acquisitionErr == nil {
		performReview(ctx, cfg, checkout, &result)
	}
	if err := os.RemoveAll(checkout); err != nil {
		result.Review = &ReviewOutcome{Status: "failed", Error: "cannot remove temporary review checkout"}
		if item.kind == savedReviewRetry {
			return result, errors.New("cannot remove temporary review checkout")
		}
		return result, errors.New("cannot remove temporary checkout")
	}
	return result, nil
}

func (item preparedWork) processAttempt(ctx context.Context, cfg Config, c Connection, version, checkout string, acquisitionErr error) (Outcome, bool, error) {
	result := item.result
	repo := result.Repository
	started := result.CheckedAt
	ref := filepath.Join(repositoryDir(repo), "attempts", newID())
	meta := Metadata{Repository: repo, ScannerVersion: version, InputFingerprint: item.fingerprint, Configuration: cfg.Deplens, Scope: Scope{Shallow: true}, StartedAt: started, Outcome: "failed"}
	err := acquisitionErr
	var output any
	if err == nil {
		err = verifyScanner(cfg.Deplens, version)
	}
	if err == nil {
		scanned := time.Now().UTC()
		meta.ScannedAt = &scanned
		result.ScannedAt = &scanned
		cfg.progress("%s: scanning %s with deplens", c.Name, repo.Path)
		output, err = analyze(ctx, cfg, checkout)
		if identityErr := verifyScanner(cfg.Deplens, version); identityErr != nil {
			err = identityErr
		}
		if err == nil || errors.Is(err, errIncompleteExtraction) {
			after, fingerprintErr := inputFingerprint(cfg.Deplens, version)
			if fingerprintErr != nil || after != item.fingerprint {
				err = errors.New("scan configuration changed during analysis")
			}
		}
	}
	needsReview := cfg.Review && (err == nil || errors.Is(err, errIncompleteExtraction))
	var cleanupErr error
	if !needsReview {
		cleanupErr = os.RemoveAll(checkout)
		if cleanupErr != nil {
			err = errors.New("cannot remove temporary checkout")
		}
	}
	result.Outcome = "complete"
	meta.Outcome = "complete"
	if err != nil {
		result.Outcome = "failed"
		meta.Outcome = "failed"
		result.Error = err.Error()
		meta.Error = err.Error()
	}
	meta.CompletedAt = time.Now().UTC()
	storageFailure := func(message string) (Outcome, error) {
		result.Outcome = "failed"
		result.Error = message
		return result, errors.New(message)
	}
	if saveErr := saveAttempt(ctx, cfg, ref, output, meta); saveErr != nil {
		result, err := storageFailure(saveErr.Error())
		return result, needsReview, err
	}
	result.Result = filepath.ToSlash(ref)
	if result.Outcome == "complete" {
		if saveErr := saveJSON(filepath.Join(cfg.ResultsDir, repositoryDir(repo), "latest.json"), redactValue(result, cfg)); saveErr != nil {
			result, err := storageFailure("cannot publish complete result")
			return result, needsReview, err
		}
	}
	if cleanupErr != nil {
		return result, false, errors.New("cannot remove temporary checkout")
	}
	return result, needsReview, nil
}
