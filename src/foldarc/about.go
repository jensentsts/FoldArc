package main

import (
	"runtime"
	"strings"

	notices "foldarc"
	"foldarc/src/ui"
)

const (
	aboutTab    = 6 // zero-based, like the other sidebar buttons
	projectURL  = "https://github.com/jensentsts/FoldArc"
	releasesURL = projectURL + "/releases"
)

func aboutMarkup(s string) string {
	return strings.NewReplacer(
		"<!--@version-->", version,
		"<!--@github-->", strings.TrimSpace(ui.GitHubMark),
		"<!--@rollLines-->", strings.TrimSpace(ui.RollLines),
	).Replace(s)
}

type changeNote struct {
	Version, Summary string
}

type changeDetail struct {
	Topic, Body string
}

type credit struct {
	Icon, Name, Role, License, Source string
	section                           string
}

var licenseTitle, _, _ = strings.Cut(notices.License, "\n")

// section refers to a heading written by tools/release.py. Register individual
// components here once their source and notices ship. Aggregate notices remain
// accessible even for components that do not have a dedicated row.
var credits = []credit{
	{"box", "FoldArc", "叠卷源代码", strings.TrimSpace(licenseTitle), projectURL, "LICENSE"},
	{"display", "Core UI 1.9.0", "Windows 界面框架 · 果核团队", "MIT License", "https://github.com/ghboke/core-ui/tree/v1.9.0", "Core UI 1.9.0"},
	{"codeBranch", "bodgit/sevenzip 1.6.5", "7z 读取库 · Matt Dainty", "BSD 3-Clause", "https://github.com/bodgit/sevenzip/tree/v1.6.5", "github.com/bodgit/sevenzip v1.6.5"},
	{"notice", "全部第三方声明", "组件、版权与许可原文", "THIRD_PARTY.txt", "", ""},
}

type aboutView struct {
	Version, Platform, Author, Copyright, Repository, Releases string
	Changes                                                    []changeNote
	Release                                                    string
	Sections                                                   []changeDetail
	Credits                                                    []credit
	Name, Source, Text                                         string
}

// Extract an intact license from the distributed file, without translating it
// or depending on a working directory. Fall back to the complete notices.
func componentText(section string) string {
	if section == "LICENSE" {
		return notices.License
	}
	if section == "" {
		return notices.ThirdParty
	}
	nl := "\n"
	if strings.Contains(notices.ThirdParty, "\r\n") {
		nl = "\r\n"
	}
	_, rest, found := strings.Cut(notices.ThirdParty, nl+nl+section)
	if !found {
		return notices.ThirdParty
	}
	divider := nl + strings.Repeat("-", 65) + nl
	header, body, found := strings.Cut(rest, divider)
	if !found || header != "" && !strings.HasPrefix(header, " | ") {
		return notices.ThirdParty
	}
	if before, _, next := strings.Cut(body, divider); next {
		end := strings.LastIndex(before, nl+nl)
		if end < 0 {
			return notices.ThirdParty
		}
		body = before[:end]
	}
	return strings.TrimSpace(body)
}

func (a *app) aboutPage() *aboutView {
	tr := a.translate
	osName := map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}[runtime.GOOS]
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	p := &aboutView{
		Version: version, Platform: strings.TrimSpace(osName + " " + arch),
		Author: "jensentsts", Copyright: "© 2026 FoldArc contributors",
		Repository: projectURL, Releases: releasesURL,
		Changes: make([]changeNote, len(releaseHistory)),
		Credits: append([]credit(nil), credits...),
	}
	lang := a.lang
	if lang < 0 || lang >= len(releaseText{}) {
		lang = 0
	}
	for i, r := range releaseHistory {
		p.Changes[i] = changeNote{r.Version, r.Summary[lang]}
		if i+1 == a.changeID {
			p.Release = r.Version + "   ·   " + r.Title[lang]
			p.Sections = make([]changeDetail, len(r.Sections))
			for j, entry := range r.Sections {
				p.Sections[j] = changeDetail{entry.Topic[lang], entry.Body[lang]}
			}
		}
	}
	for i := range p.Credits {
		c := &p.Credits[i]
		c.Name, c.Role = tr(c.Name), tr(c.Role)
	}
	if i := a.noticeID; i > 0 && i <= len(p.Credits) {
		c := p.Credits[i-1]
		p.Name, p.Source = c.Name, c.Source
		p.Text = componentText(c.section)
	}
	return p
}

// Only open project URLs selected by the application, never command text.
func aboutURL(index, noticeID int) string {
	switch index {
	case 0:
		return projectURL
	case 1:
		return releasesURL
	case 2:
		if noticeID > 0 && noticeID <= len(credits) {
			return credits[noticeID-1].Source
		}
	}
	return ""
}
