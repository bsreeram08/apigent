package commands

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bsreeram08/apigent/internal/storage"
	"github.com/bsreeram08/apigent/pkg/types"
	"github.com/urfave/cli/v3"
)

// HistoryCommand creates the history command
func HistoryCommand(db storage.DB) *cli.Command {
	return &cli.Command{
		Name:    "history",
		Aliases: []string{"hist", "h"},
		Usage:   "Show execution history for a request",
		Commands: []*cli.Command{
			historyDeleteCommand(db),
			historyClearCommand(db),
		},
		Flags: []cli.Flag{
			&cli.IntFlag{
				Name:    "limit",
				Aliases: []string{"n", "l"},
				Usage:   "Limit number of entries",
				Value:   10,
			},
			&cli.BoolFlag{
				Name:    "json",
				Aliases: []string{"j"},
				Usage:   "JSON output",
			},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			args := c.Args()
			if args.Len() < 1 {
				return fmt.Errorf("request name argument is required")
			}
			name := args.Get(0)
			limit := c.Int("limit")

			req, err := db.GetRequestByName(name)
			if err != nil {
				return fmt.Errorf("request not found: %s", name)
			}

			history, err := db.GetHistory(req.ID, limit)
			if err != nil {
				return fmt.Errorf("failed to get history: %w", err)
			}

			if jsonOutput(c) {
				out := make([]recordSummary, 0, len(history))
				for _, h := range history {
					out = append(out, recordSummaryOf(h))
				}
				return writeJSON(os.Stdout, out)
			}

			if len(history) == 0 {
				fmt.Printf("No execution history for '%s'\n", name)
				return nil
			}

			// Print table header
			fmt.Printf("┌─ History: %s ───────────────────────────────────────────────────┐\n", name)
			fmt.Println("│  #   ID         STATUS   DURATION   SIZE     TIMESTAMP           │")
			fmt.Println("├────────────────────────────────────────────────────────────────────┤")

			for i, h := range history {
				timestamp := time.Unix(h.Timestamp, 0).Format("2006-01-02 15:04:05")
				status := fmt.Sprintf("%d", h.StatusCode)
				if h.StatusCode == 0 && h.Error != "" {
					status = "ERR"
				}
				duration := fmt.Sprintf("%dms", h.DurationMs)
				size := formatBytes(h.SizeBytes)

				fmt.Printf("│  %d   %-8s   %-6s   %-8s   %-8s %s\n",
					i+1, h.ShortID(), status, duration, size, timestamp)
				if h.Error != "" {
					fmt.Printf("│       ERROR: %s\n", h.Error)
				}

				if h.BodyNotRecorded {
					fmt.Println("│       RESP: (body not recorded)")
				} else if h.Response != "" {
					preview := h.Response
					if len(preview) > 60 {
						preview = preview[:60] + "..."
					}
					preview = strings.ReplaceAll(preview, "\n", " ")
					fmt.Printf("│       RESP: %s\n", preview)
				}
			}

			fmt.Println("└────────────────────────────────────────────────────────────────────┘")

			return nil
		}),
	}
}

// recordSummary is one execution record in `history --json` and
// `timeline --json`. Error is masked as stored.
type recordSummary struct {
	ID           string `json:"id"`
	ShortID      string `json:"short_id"`
	Request      string `json:"request,omitempty"`
	Time         string `json:"time"`
	OK           bool   `json:"ok"`
	Status       int    `json:"status,omitempty"`
	DurationMs   int64  `json:"duration_ms"`
	SizeBytes    int64  `json:"size_bytes"`
	Error        string `json:"error,omitempty"`
	FailurePhase string `json:"failure_phase,omitempty"`
}

func recordSummaryOf(h *types.ExecutionHistory) recordSummary {
	return recordSummary{
		ID:           h.ID,
		ShortID:      h.ShortID(),
		Request:      h.RequestName,
		Time:         h.Time().Format(time.RFC3339),
		OK:           !h.Failed(),
		Status:       h.StatusCode,
		DurationMs:   h.DurationMs,
		SizeBytes:    h.SizeBytes,
		Error:        h.Error,
		FailurePhase: h.FailurePhase,
	}
}

// formatBytes formats byte size to human readable string
func formatBytes(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%dB", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(bytes)/(1024*1024))
}

// historyConfirmIsInteractive reports whether history clear may ask for
// confirmation; replaced in tests.
var historyConfirmIsInteractive = func() bool {
	return saveStdinIsTerminal()
}

// historyResult is the JSON output of history delete and history clear.
type historyResult struct {
	OK      bool     `json:"ok"`
	Request string   `json:"request,omitempty"`
	Deleted []string `json:"deleted"`
}

func historyDeleteCommand(db storage.DB) *cli.Command {
	return &cli.Command{
		Name:      "delete",
		Aliases:   []string{"rm"},
		Usage:     "Delete execution records by id",
		ArgsUsage: "<id> [id...]",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "JSON output"},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() < 1 {
				return cli.Exit("execution id is required: apigent history delete <id> (ids are in: apigent history <request>)", 2)
			}
			// Look every id up first, so a typo deletes nothing.
			var records []*types.ExecutionHistory
			for _, id := range c.Args().Slice() {
				rec, err := db.GetHistoryByID(id)
				if err != nil {
					return err
				}
				records = append(records, rec)
			}
			out := historyResult{OK: true, Deleted: []string{}}
			for _, rec := range records {
				if err := db.DeleteHistory(rec.ID); err != nil {
					return fmt.Errorf("failed to delete %s: %w", rec.ShortID(), err)
				}
				out.Deleted = append(out.Deleted, rec.ID)
				if !jsonOutput(c) {
					fmt.Printf("✓ Deleted execution %s (%s)\n", rec.ShortID(), rec.RequestName)
				}
			}
			if jsonOutput(c) {
				return writeJSONLine(os.Stdout, out)
			}
			return nil
		}),
	}
}

func historyClearCommand(db storage.DB) *cli.Command {
	return &cli.Command{
		Name:      "clear",
		Usage:     "Delete every execution record of a request",
		ArgsUsage: "<request>",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y", "force"}, Usage: "Delete without asking"},
			&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "JSON output"},
		},
		Action: jsonAction(func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 1 {
				return cli.Exit("request name is required: apigent history clear <request>", 2)
			}
			name := c.Args().Get(0)
			req, err := db.GetRequestByName(name)
			if err != nil {
				return fmt.Errorf("request not found: %s", name)
			}
			records, err := db.GetHistory(req.ID, 0)
			if err != nil {
				return fmt.Errorf("failed to get history: %w", err)
			}
			if len(records) > 0 && !c.Bool("yes") {
				if !canPrompt(c, historyConfirmIsInteractive) {
					return cli.Exit(fmt.Sprintf("history clear deletes %s of %q; pass --yes to confirm", pluralizeCount(len(records), "record", "records"), name), 2)
				}
				fmt.Printf("Delete %s of %q? [y/N] ", pluralizeCount(len(records), "record", "records"), name)
				answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
					return fmt.Errorf("nothing deleted")
				}
			}
			n, err := db.ClearHistory(req.ID)
			if err != nil {
				return err
			}
			if jsonOutput(c) {
				out := historyResult{OK: true, Request: name, Deleted: []string{}}
				for _, rec := range records {
					out.Deleted = append(out.Deleted, rec.ID)
				}
				return writeJSONLine(os.Stdout, out)
			}
			fmt.Printf("✓ Deleted %s of '%s'\n", pluralizeCount(n, "record", "records"), name)
			return nil
		}),
	}
}
