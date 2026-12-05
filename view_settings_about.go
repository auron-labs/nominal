package main

import (
	"mygo-terminal/locales"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

const (
	aboutTile       = 56
	aboutLicenseBox = 320
)

func (a *app) aboutPage(c *ui.Context, p *palette) {
	a.loadSystem()
	a.aboutHeader(c, p)
	settingsSection(c, p, locales.Help(), "", nil, func() {
		settingsCard(c, p,
			linkRow(c, p, "release-notes", locales.ReleaseNotes(), "", lucide.ExternalLink(),
				func() { a.openExternal(repoURL + "/releases") }),
			linkRow(c, p, "report", locales.ReportProblem(), locales.ReportProblemCaption(), lucide.ExternalLink(),
				func() { a.openExternal(issueURL(mygo.App.Version(), a.about.systemLabel())) }),
			linkRow(c, p, "logs", locales.OpenLogsFolder(), "", lucide.FolderOpen(), a.openLogs),
		)
	})
	rows := make([]func(), len(acknowledgements))
	for i, ack := range acknowledgements {
		caption := locales.FrameworkCaption()
		if ack.author != "" {
			caption = locales.SessionCaption(ack.author, ack.license)
		}
		rows[i] = linkRow(c, p, ack.name, ack.name, caption, lucide.FileText(), func() { a.openLicense(ack) })
	}
	settingsSection(c, p, locales.Acknowledgements(), "", nil, func() { settingsCard(c, p, rows...) })
}

func (a *app) aboutHeader(c *ui.Context, p *palette) {
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(aboutTile).Height(aboutTile).Shrink(0).Radius(radiusMd).Background(p.raised).Center().Children(func() {
			ui.Icon(c, lucide.SquareTerminal()).Size(24, 24).TextColor(p.text)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, mygo.App.Name()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text)
			ui.Text(c, locales.AboutVersion(mygo.App.Version(), a.about.systemLabel())).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			if a.updatesEnabled() {
				a.updateStatus(c, p)
			}
		})
		if a.updatesEnabled() {
			a.updateButton(c, p)
		}
	})
}

// updateStatus is the line that says whether the app is up to date.
func (a *app) updateStatus(c *ui.Context, p *palette) {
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
	ui.Row(c.Key("update-status")).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(6).Height(6).Shrink(0).Radius(3).Background(dot)
		ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
	})
}

// updateButton checks for updates, and once one is found installs it.
func (a *app) updateButton(c *ui.Context, p *palette) {
	s := &a.about
	if s.available != nil {
		if primaryButton(c, "install", locales.InstallAndRestart(), nil).Disabled(s.installing).Clicked() {
			a.installUpdate()
		}
		return
	}
	if raisedButton(c, p, "check", nil, locales.CheckForUpdates()).Disabled(s.checking).Clicked() {
		a.checkForUpdates(true)
	}
}

// linkRow is a full-width button row of a card: the title and caption, and
// the icon of what it opens at its end.
func linkRow(c *ui.Context, p *palette, key, title, caption string, icon *ui.SVG, open func()) func() {
	return func() {
		row := ui.ButtonBase(c.Key(key)).MinHeight(51).Padding(12).Gap(16).AlignItems(ui.Center).Shrink(0).Justify(ui.Start).Label(title)
		if row.Hovered() {
			row.Background(p.hover)
		}
		if row.Clicked() {
			open()
		}
		row.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine()
				if caption != "" {
					ui.Text(c, caption).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				}
			})
			ui.Icon(c, icon).Size(14, 14).TextColor(p.textMuted).Shrink(0)
		})
	}
}

// licenseSheet shows the license text of the acknowledgement picked.
func (a *app) licenseSheet(c *ui.Context, p *palette) {
	s := &a.about
	sheet(c, p, &s.licenseOpen, 560, s.license.name, func() {
		sheetHeader(c, p, s.license.name, "")
		ui.Scroll(c.Key("license")).Height(aboutLicenseBox).Padding(0, 12, 0, 0).Children(func() {
			ui.Text(c, s.licenseText).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
		})
		ui.Row(c).Justify(ui.End).Children(func() {
			if raisedButton(c, p, "close", nil, locales.Close()).Clicked() {
				s.licenseOpen = false
			}
		})
	})
}
