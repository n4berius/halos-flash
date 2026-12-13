package main

// Halogen's preview models on the Settings screen (previewcmd.go does the work): the "Preview
// model" row lists preview-catalog's weights by model (Inkling-2-Mini, Flint), whether each is
// downloaded and checked, and which one serves. Enter on one that isn't downloaded starts its
// download in the background (halosd's pull preview), Enter on a downloaded one switches Halogen
// to it (preview-use), and Enter on "off" goes back to the regular models (preview-off). Each is
// asked first and goes through halosd at once, like the Flash list's downloads: a switch restarts
// Halogen, so it doesn't wait in the list of changes for S.

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	rowPreview = "Preview model"
	hsPreview  = 101 // a picker kind of its own (after pullview.go's)
)

// previewRow is one line of the preview picker: off, or one of preview-catalog's weights.
type previewRow struct {
	e      previewEntry
	off    bool
	there  bool
	status string
	note   string
	job    *pullStatus
}

func (m *model) previewCatalogLines() []previewEntry {
	return parsePreviewCatalog(readUsr(filepath.Join(m.cfg.Usr, "preview-catalog")))
}

// previewRows: off first, then Inkling-2-Mini's weights, then Flint's, in the list's order.
func (m *model) previewRows() []previewRow {
	there := map[string]bool{}
	for _, l := range m.hs.st.Previews {
		there[l.Name] = l.There
	}
	rows := []previewRow{{off: true, note: "Halogen serves its regular models: the Flash checkpoint and the NPU models"}}
	cat := m.previewCatalogLines()
	for _, model := range []string{"inkling", "flint"} {
		for _, e := range cat {
			if e.Model != model {
				continue
			}
			r := previewRow{e: e, there: there[e.Name]}
			switch {
			case r.there && e.Name == m.hs.st.Preview:
				r.status, r.note = "serving", "Halogen serves it now; off goes back to the regular models"
			case r.there:
				r.status, r.note = "on disk", "downloaded and checked: Enter switches Halogen to it (a restart)"
			default:
				r.status, r.note = "download", "not downloaded: Enter downloads it in the background (Halogen keeps serving), then switch to it here"
				if !m.hs.st.PullReady {
					r.status, r.note = "later", "it can be downloaded once Halogen's first download has finished"
				}
				if e.Access == "gated" {
					r.note += "; gated: needs your Hugging Face access (sudo halos hf-token)"
				}
				if p := m.hs.pullFor("preview", e.Name); p != nil {
					fr := flashRow{status: r.status, note: r.note}
					pullNote(&fr, p)
					r.status, r.note, r.job = fr.status, fr.note, fr.job
				}
			}
			rows = append(rows, r)
		}
	}
	return rows
}

// previewRowValue: the row's value on the Settings list.
func (m *model) previewRowValue() string {
	st := m.hs.st
	n := 0
	for _, l := range st.Previews {
		if l.There {
			n++
		}
	}
	got := fmt.Sprintf(" (%d of %d downloaded)", n, len(st.Previews))
	switch {
	case st.PreviewBad:
		return "half switched: Halogen can't start; choose one or off again"
	case st.Preview == "":
		return "off" + got
	case !st.PreviewReady:
		return st.Preview + " (its weights aren't downloaded and checked)"
	}
	return st.Preview + " (serving)" + got
}

func (m *model) previewKey(p *hsPicker, k string) {
	rows := m.previewRows()
	p.sel = clamp(p.sel, 0, len(rows)-1)
	r := rows[p.sel]
	switch k {
	case "x":
		if r.job != nil && !r.job.ended() {
			askPull(p, Request{Action: "pull-stop", Args: []string{r.job.ID}},
				"Stop the download of "+r.e.Name+"? What it downloaded so far is kept for the next try. Enter or y stops it, Esc doesn't.")
		}
		return
	case "enter", "space":
		st := m.hs.st
		switch {
		case r.off:
			if st.Preview == "" && !st.PreviewBad {
				p.err = "No preview is on: Halogen serves its regular models."
				return
			}
			askPull(p, Request{Action: "preview-off"},
				"Go back to Halogen's regular models (the Flash checkpoint and NPU models)? Halogen restarts: requests in progress stop. Enter or y switches, Esc doesn't.")
		case r.job != nil && !r.job.ended():
			p.err = r.e.Name + " is downloading already: Downloads shows how far it is, x stops it."
		case r.there && r.e.Name == st.Preview && !st.PreviewBad:
			p.err = r.e.Name + " serves already."
		case r.there:
			askPull(p, Request{Action: "preview-use", Args: []string{r.e.Name}},
				"Switch Halogen to "+r.e.Name+" ("+previewModelName(r.e.Model)+")? Halogen restarts with Peonist's preview image: requests in progress stop. "+
					"While it serves, the NPU models, the agent guard and the prompt cache on disk are off. Enter or y switches, Esc doesn't.")
		case r.status == "later":
			p.err = r.e.Name + ": " + r.note
		default:
			gated := ""
			if r.e.Access == "gated" {
				gated = " It is gated: your Hugging Face account needs access, and halOS its token (sudo halos hf-token)."
			}
			askPull(p, Request{Action: "pull", Args: []string{"preview", r.e.Name}},
				fmt.Sprintf("Download %s (about %s GiB) from huggingface.co/%s under its licence (%s) in the background? Halogen keeps serving, "+
					"and every file is checked; switch to it here once it is done.%s Enter or y downloads, Esc doesn't.",
					r.e.Name, r.e.GiB, r.e.Repo, r.e.Licence, gated))
		}
		return
	}
	was := p.sel
	p.sel = moveSel(p.sel, k, len(rows))
	if p.sel != was {
		p.err = ""
	}
}

func (m *model) viewPreview(p *hsPicker, w int) (head, list, detail []string, sel int) {
	rows := m.previewRows()
	p.sel = clamp(p.sel, 0, len(rows)-1)
	head = append(head, sDim.Render(cut("Peonist's preview images serve another model instead of the regular ones. Enter downloads or switches, ? explains, Esc goes back.", w-4)))
	if m.hs.st.PreviewBad {
		head = append(head, wrapStyled(sBad, "The switch is half done or out of date, so Halogen can't start: choose a preview or off again.", w-4)...)
	}
	cw := clamp((w-4)*30/100, 14, 34)
	head = append(head, sDim.Render(cut(fmt.Sprintf("    %-*s %-9s %5s %-6s %-7s %s", cw, "WEIGHTS", "STATUS", "GiB", "ACCESS", "LICENCE", "ABOUT"), w-4)))
	model := ""
	for i, r := range rows {
		if !r.off && r.e.Model != model {
			model = r.e.Model
			line := " " + previewModelName(model) + " "
			list = append(list, sAccent.Render(line+strings.Repeat("─", max(0, w-6-lipgloss.Width(line)))))
		}
		mark := "  "
		if r.off && m.hs.st.Preview == "" || !r.off && r.e.Name == m.hs.st.Preview {
			mark = glyph("● ", "* ")
		}
		var l string
		if r.off {
			l = fmt.Sprintf("  %s%-*s %s", mark, cw, "off", r.note)
		} else {
			lic := r.e.Licence
			if x, ok := licences[strings.ToLower(lic)]; ok {
				lic = x
			}
			l = fmt.Sprintf("  %s%-*s %-9s %5s %-6s %-7s %s", mark, cw, cut(r.e.Name, cw), cut(r.status, 9), cut(r.e.GiB, 5),
				cut(r.e.Access, 6), cut(lic, 7), r.e.About)
		}
		l = cut(l, w-4)
		if i == p.sel {
			sel = len(list)
			l = selRow(w - 4).Render(l)
		}
		list = append(list, l)
	}
	r := rows[p.sel]
	if r.off {
		detail = append(detail, sBold.Render("off"))
	} else {
		who := "  " + previewModelName(r.e.Model) + ", by " + r.e.By + " (huggingface.co/" + r.e.Repo + ")"
		detail = append(detail, sBold.Render(cut(r.e.Name, w-4))+sDim.Render(cut(who, max(0, w-4-lipgloss.Width(r.e.Name)))))
		detail = append(detail, wrapText(r.e.About, w-4)...)
	}
	detail = append(detail, wrapStyled(sDim, r.note, w-4)...)
	return
}

var previewHelp = []string{
	"A preview is Peonist's test build of another model, shipped as its own Halogen image beside the regular release. halOS pins each image by digest and downloads the weights itself, checking every file against halOS's list.", "",
	"Inkling-2-Mini (Thinking Machines Lab) reads images and takes a long context; it answers only /v1/chat/completions and /v1/models. johnlockejrr's fine-tunes of it are listed too (gated: ask for access on Hugging Face and set the token with sudo halos hf-token).",
	"Flint (RecursiveSI) is a fast model for chat and coding agents, with the full API.", "",
	"Enter on weights that aren't downloaded downloads them in the background (Halogen keeps serving; Downloads shows how far it is, x stops it). Enter on downloaded weights switches Halogen to them, and Enter on off goes back to the regular models. Both restart Halogen.",
	"While a preview serves, the Flash checkpoint, the NPU models, the agent guard and the prompt cache on disk are not used, and only the API's own settings from halogen.env apply.", "",
	"Examples", "  From a shell:   sudo halos preview list", "                  sudo halos preview pull flint-v1.1-int4",
	"                  sudo halos preview use flint-v1.1-int4", "                  sudo halos preview off",
	"                  sudo halos preview remove <name>   (deletes downloaded weights)"}
