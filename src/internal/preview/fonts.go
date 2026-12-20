package preview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Resolve the platform document font once, never for each page or cell.
func documentFonts() []string {
	switch runtime.GOOS {
	case "windows":
		dir := os.Getenv("WINDIR")
		if dir == "" {
			dir = "C:/Windows"
		}
		return []string{filepath.Join(dir, "Fonts", "msyh.ttc"), filepath.Join(dir, "Fonts", "segoeui.ttf")}
	case "darwin":
		return []string{"/System/Library/Fonts/PingFang.ttc", "/System/Library/Fonts/STHeiti Light.ttc", "/System/Library/Fonts/Helvetica.ttc"}
	default:
		choices := []string{"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "fc-match", "-f", "%{file}", "sans-serif:lang=zh-cn").Output(); err == nil {
			if file := strings.TrimSpace(string(out)); filepath.IsAbs(file) {
				choices = append([]string{file}, choices...)
			}
		}
		return choices
	}
}
