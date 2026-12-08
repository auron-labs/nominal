package main

import (
	"mygo-terminal/locales"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

const (
	aboutTile       = 56
	aboutLicenseBox = 320
)

func (a *app) aboutPage(p *palette) {
	a.loadSystem()
	a.aboutHeader(p)
	settingsSection(p, locales.Help(), "", nil, func() {
		settingsCard(p,
			a.linkRow(p, "release-notes", locales.ReleaseNotes(), "", lucide.ExternalLink(),
				func() { a.openExternal(repoURL + "/releases") }),
			a.linkRow(p, "report", locales.ReportProblem(), locales.ReportProblemCaption(), lucide.ExternalLink(),
				func() { a.openExternal(issueURL(mygo.App.Version(), a.about.systemLabel())) }),
			a.linkRow(p, "logs", locales.OpenLogsFolder(), "", lucide.FolderOpen(), a.openLogs),
		)
	})
	rows := make([]func(), len(acknowledgements))
	for i, ack := range acknowledgements {
		caption := locales.FrameworkCaption()
		if ack.author != "" {
			caption = locales.SessionCaption(ack.author, ack.license)
		}
		rows[i] = a.linkRow(p, ack.name, ack.name, caption, lucide.FileText(), func() { a.openLicense(ack) })
	}
	settingsSection(p, locales.Acknowledgements(), "", nil, func() { settingsCard(p, rows...) })
}

func (a *app) aboutHeader(p *palette) {
	ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(aboutTile), style.Height(aboutTile), style.NoShrink(true), style.Radius(radiusMd), style.Background(p.raised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(lucide.SquareTerminal()).Style(style.Width(24), style.Height(24), style.TextColor(p.text))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(mygo.App.Name()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text))
			ui.Text(locales.AboutVersion(mygo.App.Version(), a.about.systemLabel())).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
			a.dynamic(func() {
				if a.updatesEnabled() {
					a.updateStatus(p)
				}
			})
		})
		a.dynamic(func() {
			if a.updatesEnabled() {
				a.updateButton(p)
			}
		})
	})
}

// updateStatus is the line that says whether the app is up to date.
func (a *app) updateStatus(p *palette) {
	s := &a.about
	text, dot := locales.UpdateUpToDate(time.Unix(a.prefs.Get().LastUpdateCheck, 0).Format("2 Jan 2006")), p.connected
	switch {
	case s.err != "":
		text, dot = s.err, p.failed
	case s.installing:
		text, dot = locales.UpdateInstalling(int(s.progress*100)), p.connecting
	case s.checking:
		text, dot = locales.UpdateChecking(), p.connecting
	case s.available != nil:
		text, dot = locales.UpdateAvailable(s.available.Version), p.connecting
	case a.prefs.Get().LastUpdateCheck == 0:
		text, dot = locales.UpdateNeverChecked(), p.offline
	}
	ui.Row().Key("update-status").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.NoShrink(true), style.Radius(3), style.Background(dot))
		ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
	})
}

// updateButton checks for updates, and once one is found installs it.
func (a *app) updateButton(p *palette) {
	s := &a.about
	if s.available != nil {
		primaryButton("install", locales.InstallAndRestart(), nil).Disabled(s.installing).OnClick(func() {
			a.installUpdate()
		})
		return
	}
	raisedButton(p, "check", nil, locales.CheckForUpdates()).Disabled(s.checking).OnClick(func() {
		a.checkForUpdates(true)
	})
}

// linkRow is a full-width button row of a card: the title and caption, and
// the icon of what it opens at its end.
func (a *app) linkRow(p *palette, key, title, caption string, icon *ui.SVG, open func()) func() {
	return func() {
		row := ui.ButtonBase().Key(key).Style(style.MinHeight(51), style.Padding(12), style.Gap(16), style.Align(style.Center), style.NoShrink(true), style.Justify(style.Start), style.Hover(style.Background(p.hover))).Label(title)
		row.OnClick(a.act(open))
		row.Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true))
				if caption != "" {
					ui.Text(caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
				}
			})
			ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.NoShrink(true))
		})
	}
}

// licenseSheet shows the license text of the acknowledgement picked.
func (a *app) licenseSheet(p *palette) {
	a.sheet(p, &a.about.licenseOpen, 560, func() string { return a.about.license.name }, func() {
		sheetHeader(p, a.about.license.name, "")
		ui.ScrollView().Key("license").TrackScroll(a.scrollFor("license")).Style(style.Height(aboutLicenseBox), style.Padding(0, 12, 0, 0)).Children(func() {
			a.dynamic(func() {
				ui.Text(a.about.licenseText).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
			})
		})
		ui.Row().Style(style.Justify(style.End)).Children(func() {
			raisedButton(p, "close", nil, locales.Close()).OnClick(a.act(func() {
				a.about.licenseOpen = false
			}))
		})
	})
}
