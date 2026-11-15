// Command esctest2run runs esctest2 against the headless VT core.
//
// It starts esctest2 as the child of a real PTY. The terminal core parses the
// escape sequences esctest emits and writes query replies back to the PTY, so
// the suite exercises the same path as the GUI without opening a window.
//
// Usage (from the repository root):
//
//	go run ./tests/esctest2run
//	go run ./tests/esctest2run -include CUPTests
//	go run ./tests/esctest2run -per-class
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

type config struct {
	script          string
	include         string
	logfile         string
	maxVT           int
	responseTimeout float64
	deadline        time.Duration
	classDeadline   time.Duration
	cols            int
	rows            int
	python          string
	stopOnFailure   bool
	perClass        bool
	classList       string
}

type result struct {
	log      string
	timedOut bool
}

func main() {
	cfg := config{}
	flag.StringVar(&cfg.script, "esctest", "tests/esctest2/esctest/esctest.py", "path to esctest.py")
	flag.StringVar(&cfg.include, "include", ".*", "esctest --include regex")
	flag.StringVar(&cfg.logfile, "logfile", "/tmp/esctest2-term.log", "esctest result log")
	flag.IntVar(&cfg.maxVT, "max-vt-level", 4, "esctest --max-vt-level")
	flag.Float64Var(&cfg.responseTimeout, "timeout", 1.0, "esctest response timeout in seconds")
	flag.DurationVar(&cfg.deadline, "deadline", 15*time.Minute, "maximum run time")
	flag.DurationVar(&cfg.classDeadline, "class-deadline", 45*time.Second, "per-class time limit in -per-class mode")
	flag.IntVar(&cfg.cols, "cols", 80, "terminal columns")
	flag.IntVar(&cfg.rows, "rows", 25, "terminal rows")
	flag.StringVar(&cfg.python, "python", "python3", "Python interpreter")
	flag.BoolVar(&cfg.stopOnFailure, "stop-on-failure", false, "stop at the first failing test")
	flag.BoolVar(&cfg.perClass, "per-class", false, "run each test class in a fresh terminal session")
	flag.StringVar(&cfg.classList, "class-list", "tests/esctest2/esctest/tests/__init__.py", "file listing the test classes")
	flag.Parse()

	absScript, err := filepath.Abs(cfg.script)
	if err != nil {
		fatal(err)
	}
	cfg.script = absScript

	if cfg.perClass {
		if code := runPerClass(cfg); code != 0 {
			os.Exit(code)
		}
		return
	}

	res := run(cfg, cfg.include, cfg.logfile, cfg.deadline)
	fmt.Print(res.log)
	fmt.Fprintf(os.Stderr, "\nesctest2 finished (log: %s)\n", cfg.logfile)
	os.Exit(exitCode(res))
}

func runPerClass(cfg config) int {
	classes, err := loadClasses(cfg.classList)
	if err != nil {
		fmt.Fprintf(os.Stderr, "esctest2: %v\n", err)
		return 2
	}
	dir, err := os.MkdirTemp("", "esctest2-classes-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "esctest2: %v\n", err)
		return 2
	}

	var totalPassed, totalKnown, totalFailed, unknown int
	fmt.Printf("%-32s %8s %8s %8s\n", "class", "passed", "known", "failed")
	for _, class := range classes {
		logPath := filepath.Join(dir, class+".log")
		include := "^" + regexp.QuoteMeta(class) + `\.`
		res := run(cfg, include, logPath, cfg.classDeadline)
		passed, known, failed, ok := parseSummary(res.log)
		if !ok {
			unknown++
			reason := "no summary"
			if res.timedOut {
				reason = "timeout"
			}
			fmt.Printf("%-32s %8s %8s %8s  %s\n", class, "-", "-", "-", reason)
			continue
		}
		totalPassed += passed
		totalKnown += known
		totalFailed += failed
		status := ""
		if failed > 0 {
			status = "FAIL"
		}
		fmt.Printf("%-32s %8d %8d %8d  %s\n", class, passed, known, failed, status)
	}
	_ = os.RemoveAll(dir)
	fmt.Printf("\nTOTAL: %d passed, %d known bugs, %d failed, %d unknown\n",
		totalPassed, totalKnown, totalFailed, unknown)
	if totalFailed > 0 || unknown > 0 {
		return 1
	}
	return 0
}

func run(cfg config, include, logfile string, deadline time.Duration) result {
	absLog, err := filepath.Abs(logfile)
	if err != nil {
		fatal(err)
	}
	_ = os.Remove(absLog)

	args := []string{
		cfg.script,
		"--expected-terminal=xterm",
		"--xterm-checksum=334",
		"--max-vt-level=" + strconv.Itoa(cfg.maxVT),
		"--include=" + include,
		"--no-print-logs",
		"--logfile=" + absLog,
		"--timeout=" + strconv.FormatFloat(cfg.responseTimeout, 'f', 2, 64),
	}
	if cfg.stopOnFailure {
		args = append(args, "--stop-on-failure")
	}

	sess, err := session.Start(session.Config{
		Name: cfg.python,
		Args: args,
		Dir:  filepath.Dir(cfg.script),
		Cols: cfg.cols,
		Rows: cfg.rows,
		Init: func(sc *vt.Screen) error {
			// xterm-like defaults: esctest's reset assumes these values when
			// testing OSC 110/111.
			sc.SetDefaultColors(vt.RGBColor(0, 0, 0), vt.RGBColor(0xff, 0xff, 0xff), vt.RGBColor(0, 0, 0))
			// A cell size is needed by the window-size reports.
			sc.SetCellSize(8, 16)
			return nil
		},
	})
	if err != nil {
		return result{log: "failed to start esctest: " + err.Error()}
	}

	timedOut := false
	select {
	case <-sess.Done():
	case <-time.After(deadline):
		timedOut = true
		sess.Close()
	}

	log, _ := os.ReadFile(absLog)
	return result{log: string(log), timedOut: timedOut}
}

func exitCode(res result) int {
	if res.timedOut {
		return 2
	}
	if !strings.Contains(res.log, "***") {
		fmt.Fprintln(os.Stderr, "esctest2: no summary in log (crashed or produced no tests)")
		return 2
	}
	if strings.Contains(res.log, "FAILED") {
		return 1
	}
	return 0
}

var (
	classRe   = regexp.MustCompile(`from tests\.\w+ import (\w+Tests)`)
	summaryRe = regexp.MustCompile(`(?i)\*\*\* (\d+) tests? passed, (\d+) known bugs?, (\d+) (?:tests? failed|tests? FAILED) \*\*\*`)
)

func loadClasses(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var classes []string
	for _, m := range classRe.FindAllStringSubmatch(string(data), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			classes = append(classes, m[1])
		}
	}
	sort.Strings(classes)
	return classes, nil
}

func parseSummary(log string) (passed, known, failed int, ok bool) {
	m := summaryRe.FindStringSubmatch(log)
	if m == nil {
		return 0, 0, 0, false
	}
	passed, _ = strconv.Atoi(m[1])
	known, _ = strconv.Atoi(m[2])
	failed, _ = strconv.Atoi(m[3])
	return passed, known, failed, true
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "esctest2: %v\n", err)
	os.Exit(2)
}
