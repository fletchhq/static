package content

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"strings"
	"time"
)

// gitDates runs one git log over the source directory and returns the last
// commit date of each file, keyed by its path below the directory. It
// returns nil when the directory is not on disk or git fails.
func gitDates(src Source) map[string]time.Time {
	if st, err := os.Stat(src.dir); err != nil || !st.IsDir() {
		return nil
	}
	cmd := exec.Command("git", "-c", "core.quotepath=off", "log", "--name-only", "--relative", "--format=%cs", "--", ".")
	cmd.Dir = src.dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseGitDates(out)
}

// parseGitDates reads `git log --name-only --format=%cs` output: a date
// line, then the files of that commit. Newest commits come first, so the
// first date seen for a file wins.
func parseGitDates(out []byte) map[string]time.Time {
	dates := map[string]time.Time{}
	var cur time.Time
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if d, err := time.Parse(time.DateOnly, line); err == nil && len(line) == len(time.DateOnly) {
			cur = d
			continue
		}
		if _, seen := dates[line]; !seen && !cur.IsZero() {
			dates[line] = cur
		}
	}
	return dates
}
