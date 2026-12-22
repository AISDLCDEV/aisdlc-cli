package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/aisdlcdev/aisdlc-cli/internal/api"
	"github.com/aisdlcdev/aisdlc-cli/internal/config"
	"github.com/aisdlcdev/aisdlc-cli/internal/ui"
)

// layerNames are the report groupings of the eight attributes (L4 is coaching, not scored).
var layerNames = map[string]string{"L1": "Outcome", "L2": "Engineering context", "L3": "Workflow & governance"}

var notObservedReasons = map[string]string{"no_transcript": "no agent transcript was shared"}

// cmdReport prints the learner report as a readable summary; --json prints the API response unchanged.
func cmdReport(args []string, stdout io.Writer, envOpts EnvOptions) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Print the raw report JSON")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("missing <submission_id> argument")
	}
	submissionID := fs.Arg(0)
	cfg, err := config.LoadUserConfig()
	if err != nil {
		return err
	}
	raw, err := api.NewClient(cfg.APIURL, cfg.Token).GetReport(submissionID)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	if *asJSON {
		fmt.Fprintln(stdout, string(b))
		return nil
	}
	var r api.LearnerReport
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf("read report: %w", err)
	}
	renderReport(printer(stdout, envOpts), &r, webBaseURL(cfg.APIURL, cfg.WebURL, os.Getenv("AISDLC_WEB_URL")))
	return nil
}

// scoreBar draws a score out of 100 as a bar of barWidth cells, coloured by how good it is.
func scoreBar(p *ui.Printer, score float64) string {
	filled := int(score/100*barWidth + 0.5)
	filled = max(0, min(barWidth, filled))
	bar := strings.Repeat("█", filled)
	switch {
	case score >= 75:
		bar = p.Good(bar)
	case score >= 50:
		bar = p.Warn(bar)
	default:
		bar = p.Bad(bar)
	}
	return bar + p.Dim(strings.Repeat("░", barWidth-filled))
}

const barWidth = 20

func renderReport(p *ui.Printer, r *api.LearnerReport, webBase string) {
	sub := ""
	if r.InstanceID != "" {
		sub = fmt.Sprintf("%s · %s mode", r.InstanceID, r.Mode)
	}
	p.Title("Report for submission "+r.SubmissionID, sub)
	score := p.Bold(fmt.Sprintf("Score: %.0f/100", r.Headline.Score))
	var notes []string
	switch {
	case r.Headline.Capped && r.Headline.CapKind == "no_involvement":
		notes = append(notes, "capped: your agent did the work without your direction or review")
	case r.Headline.Capped:
		notes = append(notes, "capped: a critical invariant was broken")
	}
	if r.Headline.Provisional {
		notes = append(notes, "provisional")
	}
	for _, n := range notes {
		score += " " + p.Dim("("+n+")")
	}
	p.Line("  " + score)
	p.Line("  " + scoreBar(p, r.Headline.Score))

	attrs := r.Attributes
	sort.SliceStable(attrs, func(i, j int) bool { return attrs[i].Layer < attrs[j].Layer })
	width := 0
	for _, a := range attrs {
		width = max(width, len([]rune(a.Name)))
	}
	layer := ""
	for _, a := range attrs {
		if a.Layer != layer {
			layer = a.Layer
			p.Section(layerNames[a.Layer])
		}
		pad := strings.Repeat(" ", width-len([]rune(a.Name)))
		if a.Observed {
			p.Line(fmt.Sprintf("  %s%s  %s %3.0f", a.Name, pad, scoreBar(p, a.Score), a.Score))
		} else {
			p.Line(fmt.Sprintf("  %s%s  %s", a.Name, pad, p.Dim("not observed")))
		}
		if a.Summary != "" {
			p.Note("  " + a.Summary)
		}
	}

	if r.Workflow != nil && r.Workflow.Observed {
		p.Section("How you worked with your agent")
		p.Para(r.Workflow.Summary)
	}

	if len(r.NotObserved) > 0 {
		p.Section("Not observed (not counted against you)")
		var items []string
		for _, n := range r.NotObserved {
			if n.Reason == "not_tested" { // the criterion already says the mission doesn't test it
				items = append(items, n.Criterion)
				continue
			}
			reason := notObservedReasons[n.Reason]
			if reason == "" {
				reason = strings.ReplaceAll(n.Reason, "_", " ")
			}
			items = append(items, n.Criterion+": "+reason)
		}
		p.Bullets(items...)
	}

	passed := 0
	var issues []string
	for _, f := range r.Findings {
		if f.Severity == "info" {
			passed++
			continue
		}
		issues = append(issues, p.Bold(f.Severity)+"  "+f.Claim)
	}
	if len(issues) > 0 {
		p.Section("What cost you points")
		for _, f := range issues {
			p.Warning(f)
		}
	}
	if passed > 0 {
		p.Section("What went well")
		p.Success(plural(passed, "passed check or test", "passed checks and tests") + " (see the full report)")
	}
	if len(r.Coaching) > 0 {
		p.Section("Coaching")
		items := make([]string, len(r.Coaching))
		for i, c := range r.Coaching {
			items[i] = c.Text
		}
		p.Bullets(items...)
	}
	if r.NextPractice != "" {
		p.Section("What to practise next")
		p.Para(r.NextPractice)
	}
	p.Blank()
	if webBase != "" {
		p.Para("Full report with evidence: " + p.Accent(fmt.Sprintf("%s/submissions/%s/report", webBase, r.SubmissionID)))
	}
	p.Para(fmt.Sprintf("Raw JSON: `aisdlc report %s --json`", r.SubmissionID))
	p.Blank()
}

// webBaseURL is where the web app's report page lives: AISDLC_WEB_URL if set, the web app the device login went to, the
// local dev web app when the API is local, otherwise unknown (no link rather than a guessed one).
func webBaseURL(apiURL, loginWeb, override string) string {
	if override != "" {
		return strings.TrimRight(override, "/")
	}
	if loginWeb != "" {
		return loginWeb
	}
	u, err := url.Parse(apiURL)
	if err != nil {
		return ""
	}
	switch h := u.Hostname(); h {
	case "localhost", "127.0.0.1":
		return "http://localhost:3000"
	case "api.aisdlc.dev":
		return "https://aisdlc.dev"
	}
	return ""
}

// webOrigin is the scheme and host of the device login's verification URL, or "" if it has none.
func webOrigin(verificationURL string) string {
	u, err := url.Parse(verificationURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
