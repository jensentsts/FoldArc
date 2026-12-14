package main

import (
	"context"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Only installed tools, selected explicitly by the user. Never resolve a
// converter from the archive, working directory, or a relative PATH entry.
func documentTool(kicad bool) string {
	names := []string{"soffice", "libreoffice"}
	if kicad {
		names = []string{"kicad-cli"}
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
			return p
		}
	}
	var paths []string
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("ProgramFiles")
		if !filepath.IsAbs(base) {
			return ""
		}
		if kicad {
			paths, _ = filepath.Glob(filepath.Join(base, "KiCad", "*", "bin", "kicad-cli.exe"))
			slices.SortFunc(paths, func(a, b string) int {
				if natural(a, b) {
					return 1
				}
				if a == b {
					return 0
				}
				return -1
			})
		} else {
			paths = []string{filepath.Join(base, "LibreOffice", "program", "soffice.com"), filepath.Join(base, "LibreOffice", "program", "soffice.exe")}
		}
	case "darwin":
		if kicad {
			paths = []string{"/Applications/KiCad/KiCad.app/Contents/MacOS/kicad-cli"}
		} else {
			paths = []string{"/Applications/LibreOffice.app/Contents/MacOS/soffice"}
		}
	}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}
func (d *previewData) convertDocument(ctx context.Context, raw []byte) bool {
	pcb := oneOf(d.ext, "kicad_pcb kicad_sch")
	if pcb && !d.options.EngineeringTools || !pcb && (!d.options.OfficeGraphics || !oneOf(d.ext, "ppt pptx pps ppsx potx doc docx dotx xls xlsx xltx odp ods odt vsd vsdx dxf")) {
		return false
	}
	tool := documentTool(pcb)
	if tool == "" {
		return false
	}
	root, err := d.options.TempRoot.newDir("preview", "render-*")
	if err != nil {
		return false
	}
	defer os.RemoveAll(root)
	src := filepath.Join(root, "document."+d.ext)
	dest := filepath.Join(root, "document.pdf")
	if os.WriteFile(src, raw, 0400) != nil {
		return false
	}
	var args []string
	if pcb {
		if d.ext == "kicad_sch" {
			args = []string{"sch", "export", "pdf", "--output", dest, src}
		} else {
			args = []string{"pcb", "export", "pdf", "--output", dest, "--layers", "F.Cu,B.Cu,Edge.Cuts", "--mode-single", src}
		}
	} else {
		profile := filepath.ToSlash(filepath.Join(root, "profile"))
		if !strings.HasPrefix(profile, "/") {
			profile = "/" + profile
		}
		uri := url.URL{Scheme: "file", Path: profile}
		args = []string{"-env:UserInstallation=" + uri.String(), "--headless", "--norestore", "--nodefault", "--convert-to", "pdf", "--outdir", root, src}
	}
	timed, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(timed, tool, args...)
	cmd.Dir = root
	hideHelper(cmd)
	if cmd.Run() != nil {
		return false
	}
	file, err := os.Open(dest)
	if err != nil {
		return false
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, 32<<20+1))
	return err == nil && len(b) <= 32<<20 && d.pdfPages(ctx, b)
}
