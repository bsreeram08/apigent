package leveldbx

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bsreeram08/apigent/internal/brand"
)

// holderFileName is the file inside the store that names the process holding
// its lock. LevelDB ignores files it doesn't know.
const holderFileName = "HOLDER"

// subcommand matches what may be shown of a command line. The rest of it can
// contain secrets and is never recorded.
var subcommand = regexp.MustCompile(`^[a-z][a-z-]{0,19}$`)

type holder struct {
	pid       int
	command   string
	suspended bool
}

// writeHolder records this process as the lock holder. It is best effort: the
// record only improves an error message.
func writeHolder(path string) {
	record := strconv.Itoa(os.Getpid()) + "\n"
	if len(os.Args) > 1 && subcommand.MatchString(os.Args[1]) {
		record += os.Args[1] + "\n"
	}
	_ = os.WriteFile(filepath.Join(path, holderFileName), []byte(record), 0600)
}

func removeHolder(path string) {
	_ = os.Remove(filepath.Join(path, holderFileName))
}

// findHolder returns the recorded lock holder. A crashed process leaves its
// record behind and its PID can be reused, so ok is false unless the PID is a
// running apigent that started before the record was written.
func findHolder(path string) (h holder, ok bool) {
	file := filepath.Join(path, holderFileName)
	info, err := os.Stat(file)
	if err != nil {
		return h, false
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return h, false
	}
	pidText, command, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return h, false
	}

	state, started, program, ok := inspectProcess(pid)
	// ps reports whole seconds, and on Linux can be a second off.
	if !ok || !isApigent(program) || started.After(info.ModTime().Add(2*time.Second)) {
		return h, false
	}
	h = holder{pid: pid, command: brand.Name, suspended: state == 'T'}
	if subcommand.MatchString(command) {
		h.command += " " + command
	}
	return h, true
}

// inspectProcess asks ps for a process's state, start time and program.
func inspectProcess(pid int) (state byte, started time.Time, program string, ok bool) {
	cmd := exec.Command("ps", "-o", "state=,lstart=,comm=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return 0, started, "", false
	}
	// "T+ Wed Dec 23 17:48:26 2026 /usr/local/bin/apigent"
	fields := strings.Fields(string(out))
	if len(fields) < 7 {
		return 0, started, "", false
	}
	started, err = time.ParseInLocation("Jan 2 15:04:05 2006", strings.Join(fields[2:6], " "), time.Local)
	if err != nil {
		return 0, started, "", false
	}
	return fields[0][0], started, strings.Join(fields[6:], " "), true
}

// isApigent reports whether program is apigent under one of its names, or
// the same executable as this process.
func isApigent(program string) bool {
	name := filepath.Base(program)
	known := append([]string{brand.Name, brand.LegacyName}, brand.AgentBinaryNames...)
	if self, err := os.Executable(); err == nil {
		known = append(known, filepath.Base(self))
	}
	for _, k := range known {
		// Linux cuts the name to 15 characters.
		if name == k || len(name) == 15 && strings.HasPrefix(k, name) {
			return true
		}
	}
	return false
}
