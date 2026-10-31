package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/tasks"
)

func TestAnalysisDTOKeepsCapturedImageIdentity(t *testing.T) {
	const capturedAssetID int64 = 9007199254740993
	task := automation.AnalysisTask{PageID: 18,
		Snapshot: automation.AnalysisSnapshot{PageID: 18, AssetID: capturedAssetID},
		Result:   &automation.ModelResult{Items: []automation.Item{}},
	}
	response := analysisDTO(task)
	// The delivered baseline is an independent value. A later image replacement
	// must not rewrite which original image produced this result.
	task.Snapshot.AssetID = 19
	if response.CapturedAssetID == nil || *response.CapturedAssetID != capturedAssetID {
		t.Fatal("delivery lost its captured image", response.CapturedAssetID)
	}
	body, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["captured_asset_id"] != "9007199254740993" || decoded["page_id"] != "18" {
		t.Fatal("captured asset did not use its distinct exact string identity", string(body))
	}
}

func TestWaitTaskReturnsReceiptWhenInlineReadExpires(t *testing.T) {
	for _, readErr := range []error{
		context.DeadlineExceeded,
		fmt.Errorf("write failed: %w", &net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded}),
	} {
		t.Run(readErr.Error(), func(t *testing.T) {
			t.Parallel()
			calls := 0
			receipt := automation.AnalysisTask{Base: tasks.Base{ID: 42, Status: tasks.StatusRunning}, PageID: 8}
			got, err := waitTask(context.Background(), func(ctx context.Context) (automation.AnalysisTask, error) {
				calls++
				if calls == 1 {
					return receipt, nil
				}
				// A database driver's socket timeout need not wrap the context error.
				// The accepted task still has a receipt that the frontend can poll.
				<-ctx.Done()
				return automation.AnalysisTask{}, readErr
			})
			if err != nil || got.ID != receipt.ID || got.Status != receipt.Status || got.PageID != receipt.PageID {
				t.Fatalf("lost accepted task after inline wait: got %+v, error %v", got, err)
			}
		})
	}
}

func TestWaitTaskPreservesParentCancellationAndReadFailure(t *testing.T) {
	readFailure := errors.New("database unavailable")
	for _, tc := range []struct {
		name   string
		seen   bool
		cancel bool
		want   error
	}{
		{name: "read failure before receipt", want: readFailure},
		{name: "read failure after receipt", seen: true, want: readFailure},
		{name: "parent cancelled after receipt", seen: true, cancel: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			_, err := waitTask(ctx, func(context.Context) (automation.AnalysisTask, error) {
				calls++
				if tc.seen && calls == 1 {
					return automation.AnalysisTask{Base: tasks.Base{ID: 42, Status: tasks.StatusRunning}}, nil
				}
				if tc.cancel {
					cancel()
				}
				return automation.AnalysisTask{}, readFailure
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCapturedImageIsOmittedWithoutAnAnalysisSnapshot(t *testing.T) {
	for _, value := range []any{
		analysisDTO(automation.AnalysisTask{PageID: 18}),
		analysisDTO(automation.AnalysisTask{Snapshot: automation.AnalysisSnapshot{AssetID: -1}}),
		prefillDTO(automation.PrefillTask{PageID: 18, Input: automation.Input{AssetID: 19}}),
	} {
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Fatal(err)
		}
		if _, exists := decoded["captured_asset_id"]; exists {
			t.Fatal("receipt or prefill invented an analysis image baseline", string(body))
		}
	}
}
