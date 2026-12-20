package system

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
)

type WindowsAdapter struct{}

type MacAdapter struct{ posixBase }

type LinuxAdapter struct{ posixBase }

type posixBase struct{}

var (
	windowsT3Images     = []string{"T3 Code.exe", "T3 Code (Beta).exe", "T3 Code (Nightly).exe"}
	windowsClaudeImages = []string{"Claude.exe"}
	windowsAgyImages    = []string{"Antigravity.exe", "agy.exe"}
)

func Current(systemName string) (Adapter, error) {
	switch systemName {
	case "Windows":
		return WindowsAdapter{}, nil
	case "Darwin":
		return MacAdapter{}, nil
	case "Linux":
		return LinuxAdapter{}, nil
	default:
		return nil, fmt.Errorf(
			"unsupported OS %q: Windows, macOS, and Linux are supported", systemName,
		)
	}
}

func (w WindowsAdapter) powershell(ctx context.Context, script string) string {
	encoded := utf16LEBase64(script)

	return runCapture(
		ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded,
	)
}

func (w WindowsAdapter) PIDAlive(ctx context.Context, pid int) bool {
	output := runCapture(ctx, "tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH")

	return strings.Contains(output, strconv.Itoa(pid))
}

func (w WindowsAdapter) MatchingPIDs(ctx context.Context, names []string) []int {
	var pids []int

	for _, image := range names {
		filter := fmt.Sprintf("IMAGENAME eq %s", image)
		output := runCapture(ctx, "tasklist", "/FI", filter, "/FO", "CSV", "/NH")

		for _, line := range strings.Split(output, "\n") {
			parts := strings.Split(strings.TrimSpace(line), ",")
			if len(parts) < 2 {
				continue
			}

			name := strings.Trim(parts[0], `"`)
			pidText := strings.Trim(parts[1], `"`)

			if strings.EqualFold(name, image) {
				if pid, err := strconv.Atoi(pidText); err == nil {
					pids = append(pids, pid)
				}
			}
		}
	}

	return pids
}

func (w WindowsAdapter) ClosePIDs(ctx context.Context, pids []int, force bool) {
	if len(pids) == 0 {
		return
	}

	parts := make([]string, len(pids))
	for i, pid := range pids {
		parts[i] = strconv.Itoa(pid)
	}

	pidList := strings.Join(parts, ",")

	if force {
		cmd := fmt.Sprintf("Stop-Process -Force -Id %s -ErrorAction SilentlyContinue", pidList)
		w.powershell(ctx, cmd)

		return
	}

	w.powershell(
		ctx,
		fmt.Sprintf(
			"Get-Process -Id %s -ErrorAction SilentlyContinue | ForEach-Object { "+
				"if (-not $_.CloseMainWindow())"+
				" { Stop-Process -Id $_.Id -ErrorAction SilentlyContinue } }",
			pidList,
		),
	)
}

func (WindowsAdapter) T3ProcessNames() []string          { return windowsT3Images }
func (WindowsAdapter) ClaudeProcessNames() []string      { return windowsClaudeImages }
func (WindowsAdapter) AntigravityProcessNames() []string { return windowsAgyImages }

func (WindowsAdapter) IsLink(target string) bool {
	info, err := os.Lstat(target)
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeIrregular != 0
}

func (WindowsAdapter) RemoveLink(target string) error {
	return removeLinkDefault(target)
}

func (posixBase) PIDAlive(ctx context.Context, pid int) bool {
	output := runCapture(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "pid=")

	return strings.TrimSpace(output) != ""
}

func (posixBase) MatchingPIDs(ctx context.Context, names []string) []int {
	output := runCapture(ctx, "ps", "-axo", "pid=,comm=")

	lowered := make([]string, len(names))
	for i, name := range names {
		lowered[i] = strings.ToLower(name)
	}

	var pids []int

	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}

		command := strings.ToLower(strings.Join(fields[1:], " "))
		for _, target := range lowered {
			if strings.Contains(command, target) {
				pids = append(pids, pid)

				break
			}
		}
	}

	return pids
}

func (posixBase) ClosePIDs(ctx context.Context, pids []int, force bool) {
	if len(pids) == 0 {
		return
	}

	signalFlag := "-TERM"
	if force {
		signalFlag = "-KILL"
	}

	args := make([]string, 0, len(pids)+1)
	args = append(args, signalFlag)

	for _, pid := range pids {
		args = append(args, strconv.Itoa(pid))
	}

	_ = runCapture(ctx, "kill", args...)
}

func (posixBase) IsLink(target string) bool {
	info, err := os.Lstat(target)
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeSymlink != 0
}

func (posixBase) RemoveLink(target string) error {
	return removeLinkDefault(target)
}

func (MacAdapter) T3ProcessNames() []string { return []string{"T3 Code"} }
func (MacAdapter) ClaudeProcessNames() []string {
	return []string{"Claude.app/Contents/MacOS/Claude"}
}
func (MacAdapter) AntigravityProcessNames() []string { return []string{"Antigravity.app", "agy"} }

func (LinuxAdapter) T3ProcessNames() []string {
	return []string{"t3-code", "t3code", "T3 Code"}
}
func (LinuxAdapter) ClaudeProcessNames() []string      { return []string{"claude-desktop"} }
func (LinuxAdapter) AntigravityProcessNames() []string { return []string{"antigravity", "agy"} }

func utf16LEBase64(text string) string {
	encoded := utf16.Encode([]rune(text))
	raw := make([]byte, len(encoded)*2)

	for i, r := range encoded {
		binary.LittleEndian.PutUint16(raw[i*2:], r)
	}

	return base64.StdEncoding.EncodeToString(raw)
}
