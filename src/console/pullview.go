package main

// Downloads on the Settings screen (pulljob.go does the work): the Flash list starts a listed
// checkpoint's download, the NPU list one of your own NPU checkpoints by its Hugging Face
// repository, and the Downloads row lists the jobs with their progress; x stops one. Each start
// or stop goes through halosd (actions pull and pull-stop, after a sign-in on the display), and
// the job runs in halogen's service manager, so the screen never waits for it. While a job runs
// on the Settings screen, the list is read again every few seconds.

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	rowPulls   = "Downloads"
	hsPulls    = 100 // a picker kind of its own (after halsetupview.go's)
	pullsEvery = 3 * time.Second
)

type pullsMsg struct {
	list []pullStatus
	err  error
}

type pullTick struct{}

// readPulls runs halos pulls --json (root): the jobs, running ones first.
func (m *model) readPulls() tea.Cmd {
	ctx, c := m.ctx, m.cfg
	return func() tea.Msg {
		var v []pullStatus
		err := runJSON(ctx, 20*time.Second, &v, c.Halos, "pulls", "--json")
		return pullsMsg{v, err}
	}
}

// gotPulls keeps the list, says when a job the screen saw running has ended (and reads the
// checkpoints again, so a finished one can be chosen), and reads again soon while one runs.
func (m *model) gotPulls(msg pullsMsg) tea.Cmd {
	if msg.err != nil {
		m.hs.pullsErr = cut(clean(msg.err.Error()), 200)
		return nil
	}
	m.hs.pullsErr = ""
	was := map[string]pullStatus{}
	for _, p := range m.hs.pulls {
		was[p.ID] = p
	}
	var cmds []tea.Cmd
	var list []pullStatus
	running := false
	for _, p := range msg.list {
		if !pullIDRe.MatchString(p.ID) || (p.Kind != "flash" && p.Kind != "npu") {
			continue
		}
		p.Target, p.SoFar, p.Result = clean(p.Target), clean(p.SoFar), clean(p.Result)
		for i := range p.Lines {
			p.Lines[i] = clean(p.Lines[i])
		}
		list = append(list, p)
		running = running || !p.ended()
		if old, ok := was[p.ID]; ok && !old.ended() && p.ended() {
			m.notice = pullEndNotice(p)
			cmds = append(cmds, m.readSetup())
		}
	}
	m.hs.pulls = list
	if running && !m.pullTicking {
		m.pullTicking = true
		cmds = append(cmds, after(pullsEvery, pullTick{}))
	}
	return tea.Batch(cmds...)
}

// pullTicked: read the jobs again while the Settings screen is shown.
func (m *model) pullTicked() tea.Cmd {
	m.pullTicking = false
	if m.screen != screenSettings {
		return nil
	}
	return m.readPulls()
}

func pullEndNotice(p pullStatus) string {
	switch p.State {
	case "done":
		if p.Kind == "flash" {
			return "Downloaded " + p.Target + " as " + plainOr(p.Result, "a checkpoint") + ": choose it in Flash checkpoint (Enter), then S saves."
		}
		if p.Kind == "preview" {
			return "Downloaded the preview " + p.Target + ". To serve it: Enter on it in " + rowPreview + " (or sudo halos preview use " + plainOr(p.Result, p.Target) + ")"
		}
		return "Downloaded " + p.Target + ": tick " + plainOr(p.Result, "it") + " in NPU models, then S saves."
	case "stopped":
		return "The download of " + p.Target + " was stopped; what it downloaded is kept for the next try."
	}
	last := ""
	if len(p.Lines) > 0 {
		last = ": " + p.Lines[len(p.Lines)-1]
	}
	return "The download of " + p.Target + " " + p.State + last
}

// pullFor is the newest job for one thing (a checkpoint's name, a repository), if any.
func (h *hsState) pullFor(kind, target string) *pullStatus {
	var best *pullStatus
	for i := range h.pulls {
		p := &h.pulls[i]
		if p.Kind == kind && p.Target == target && (best == nil || !p.ended() && best.ended() || p.ended() == best.ended() && p.Started > best.Started) {
			best = p
		}
	}
	return best
}

// pullState is how a job is shown in a list: running with its size so far, or how it ended.
func pullState(p pullStatus) string {
	switch p.State {
	case "running":
		if p.SoFar != "" {
			return p.SoFar + " so far"
		}
		return "starting"
	case "failed":
		return fmt.Sprintf("failed (%d)", p.Exit)
	case "unknown":
		return "not known now (halogen's service manager didn't answer)"
	}
	return p.State
}

// askPull puts a question over a picker; Enter or y sends the request, anything else drops it.
func askPull(p *hsPicker, req Request, text string) {
	p.ask, p.askText, p.err = &req, text, ""
}

func (m *model) answerAsk(p *hsPicker, k string) tea.Cmd {
	req := *p.ask
	p.ask, p.askText = nil, ""
	if k != "enter" && k != "y" && k != "Y" {
		return nil
	}
	return m.apply("", req)
}

// pullNote: a listed checkpoint that isn't on disk, with its job if one ran in the last day.
func pullNote(r *flashRow, p *pullStatus) {
	if p == nil {
		return
	}
	r.job = p
	switch p.State {
	case "running", "unknown":
		r.status = "pulling"
		r.note = "downloading in the background (" + pullState(*p) + "); Halogen keeps serving. x stops it."
	case "stopping":
		r.status = "stopping"
		r.note = "the download is stopping"
	case "done":
		r.status = "checking"
		r.note = "its last download finished; if this line stays, it was removed since: Enter downloads it again"
	default:
		last := ""
		if len(p.Lines) > 0 {
			last = " (" + p.Lines[len(p.Lines)-1] + ")"
		}
		r.note = "the last download " + pullState(*p) + last + "; Enter tries again, and keeps what it had downloaded"
	}
}

// flashPullKey: Enter on a listed checkpoint that isn't on disk downloads it, x stops its job.
func (m *model) flashPullKey(p *hsPicker, r *flashRow, k string) bool {
	switch {
	case k == "x" && r.job != nil && !r.job.ended():
		askPull(p, Request{Action: "pull-stop", Args: []string{r.job.ID}},
			"Stop the download of "+r.name+"? What it downloaded so far is kept for the next try. Enter or y stops it, Esc doesn't.")
		return true
	case (k == "enter" || k == "space") && r.job != nil && !r.job.ended():
		p.err = r.name + " is downloading already: Downloads shows how far it is, x stops it."
		return true
	case (k == "enter" || k == "space") && r.pull:
		from := ""
		if r.repo != "" {
			from = " from huggingface.co/" + r.repo
		}
		lic := ""
		if r.licence != "" {
			lic = " under its licence (" + r.licence + ")"
		}
		gated := ""
		if r.access == "gated" {
			gated = " It is gated: your Hugging Face account needs access, and halOS its token (sudo halos hf-token)."
		}
		askPull(p, Request{Action: "pull", Args: []string{"flash", r.name}},
			fmt.Sprintf("Download %s (about %s GiB)%s%s in the background? Halogen keeps serving, and every file is checked; "+
				"choose it here once it is done.%s Enter or y downloads, Esc doesn't.", r.name, r.gib, from, lic, gated))
		return true
	}
	return false
}

// --- the Downloads picker ------------------------------------------------------------------

func (m *model) pullsKey(p *hsPicker, k string) tea.Cmd {
	list := m.hs.pulls
	switch k {
	case "x":
		if len(list) == 0 {
			return nil
		}
		j := list[clamp(p.sel, 0, len(list)-1)]
		if j.ended() {
			p.err = "That download isn't running."
			return nil
		}
		askPull(p, Request{Action: "pull-stop", Args: []string{j.ID}},
			"Stop the download of "+j.Target+"? What it downloaded so far is kept for the next try. Enter or y stops it, Esc doesn't.")
		return nil
	case "r":
		return m.readPulls()
	case "enter":
		m.hsView = nil
		return nil
	}
	p.sel = moveSel(p.sel, k, len(list))
	return nil
}

func (m *model) viewPulls(p *hsPicker, w int) (head, list, detail []string, sel int) {
	head = append(head, sDim.Render(cut("x stops the selected download, r reads again, Enter or Esc goes back, ? explains.", w-4)))
	if m.hs.pullsErr != "" {
		head = append(head, wrapStyled(sBad, "Couldn't read the downloads: "+m.hs.pullsErr, w-4)...)
	}
	if len(m.hs.pulls) == 0 {
		head = append(head, "", "  No downloads now or in the last day.",
			sDim.Render(cut("  Start one from Flash checkpoint (a listed checkpoint) or NPU models (your own, by repository).", w-4)))
		return
	}
	tw := clamp((w-4)*40/100, 16, 48)
	head = append(head, sDim.Render(cut(fmt.Sprintf("  %-6s %-*s %-16s %s", "KIND", tw, "WHAT", "STATE", "STARTED"), w-4)))
	p.sel = clamp(p.sel, 0, len(m.hs.pulls)-1)
	for i, j := range m.hs.pulls {
		l := fmt.Sprintf("  %-6s %-*s %-16s %s", j.Kind, tw, cut(j.Target, tw), cut(pullState(j), 16),
			time.Unix(j.Started, 0).Format("Jan 2 15:04"))
		if j.ended() {
			l = sDim.Render(cut(l, w-4))
		}
		if i == p.sel {
			sel = len(list)
			l = selRow(w - 4).Render(cut(l, w-4))
		}
		list = append(list, l)
	}
	j := m.hs.pulls[p.sel]
	by := ""
	if j.By != "" {
		by = ", started by " + j.By
	}
	detail = append(detail, sBold.Render(cut(j.Target, w-4))+sDim.Render(cut(" (job "+j.ID+by+")", max(0, w-4-len(j.Target)))))
	for _, l := range j.Lines[max(0, len(j.Lines)-6):] {
		detail = append(detail, sDim.Render(cut("  "+l, w-4)))
	}
	if j.State == "done" && j.Result != "" {
		if j.Kind == "flash" {
			detail = append(detail, cut("Done: choose "+j.Result+" in Flash checkpoint.", w-4))
		} else if j.Kind == "preview" {
			detail = append(detail, cut("Done: switch to it in "+rowPreview+".", w-4))
		} else {
			detail = append(detail, cut("Done: tick "+j.Result+" in NPU models.", w-4))
		}
	}
	return
}

// pullsRowValue: the Downloads row's value.
func (m *model) pullsRowValue() string {
	if len(m.hs.pulls) == 0 {
		if m.hs.pullsErr != "" {
			return "couldn't be read"
		}
		return "none"
	}
	var parts []string
	for _, j := range m.hs.pulls {
		if !j.ended() {
			parts = append(parts, j.Target+" ("+pullState(j)+")")
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("none running (%d in the last day)", len(m.hs.pulls))
	}
	return strings.Join(parts, ", ")
}

var pullsHelp = []string{"Checkpoints download in the background, in halogen's own service manager: Halogen keeps serving, this screen stays free, and a download goes on when you leave it (or sign out).", "",
	"Start one from Flash checkpoint (Enter on a listed one that isn't on disk) or NPU models (+ Download your own NPU checkpoint). Every file is checked as before; a finished checkpoint is then chosen like any other, and S saves.",
	"x stops a download: what it downloaded is kept, so the next try of the same one goes on from there.", "",
	"Examples", "  From a shell:   sudo halos pulls", "                  sudo halos pulls follow <job>", "                  sudo halos flash pull <name> --detach",
	"                  sudo halos model pull <Hugging Face repo> --detach"}

// checkRepo is the NPU list's typed repository, as halosd's pull action takes it.
func checkRepo(s string) string {
	if len(s) > 200 || !hfRepoRe.MatchString(s) {
		return "Type a Hugging Face repository as owner/name, for example LiquidAI/LFM3-1.7B."
	}
	return ""
}
