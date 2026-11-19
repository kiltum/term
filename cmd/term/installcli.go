package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kiltum/term/internal/platform"
)

// cliLinkNames are the bundle binaries installed into a PATH directory. term
// alone would be enough for the UI (its OpenGL fallback resolves the symlink),
// but term-headless is the standalone companion users invoke directly.
var cliLinkNames = []string{"term", "term-headless"}

// cliLinkResult reports what one install run did.
type cliLinkResult struct {
	Dir       string
	Installed []string
	Existing  []string
	OnPath    bool
}

// chooseCLIDir resolves the target directory: an explicit --dir, else
// /usr/local/bin when it is writable, else ~/.local/bin (created on use).
func chooseCLIDir(explicit string, usrLocalWritable bool, home string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	if usrLocalWritable {
		return "/usr/local/bin", nil
	}
	if home == "" {
		return "", errors.New("no home directory; pass --dir")
	}
	return filepath.Join(home, ".local", "bin"), nil
}

// bundleBinaryDir returns the directory holding this executable's siblings,
// with symlinks (for example a CLI link back into the bundle) resolved.
func bundleBinaryDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// inTranslocation reports whether macOS runs the app from a quarantined
// read-only path. A symlink into it dies after the first launch.
func inTranslocation(dir string) bool {
	return strings.Contains(dir, "/AppTranslocation/")
}

// pathContainsDir reports whether dir is on PATH.
func pathContainsDir(dir string) bool {
	dir = filepath.Clean(dir)
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry != "" && filepath.Clean(entry) == dir {
			return true
		}
	}
	return false
}

// linkTarget resolves an existing symlink's target to an absolute cleaned
// path.
func linkTarget(dir, link string) string {
	dest, err := os.Readlink(link)
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(dir, dest)
	}
	return filepath.Clean(dest)
}

// installCLILinks links cliLinkNames from bundleDir into dir. There is no
// automatic escalation: an unwritable directory is the caller's problem.
func installCLILinks(bundleDir, dir string, force bool) (cliLinkResult, error) {
	res := cliLinkResult{Dir: dir, OnPath: pathContainsDir(dir)}
	for _, name := range cliLinkNames {
		src := filepath.Join(bundleDir, name)
		if _, err := os.Stat(src); err != nil {
			return res, fmt.Errorf("%s not found next to term (%s); reinstall term.app", name, src)
		}
		link := filepath.Join(dir, name)
		info, err := os.Lstat(link)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.Symlink(src, link); err != nil {
				return res, fmt.Errorf("link %s: %w", link, err)
			}
			res.Installed = append(res.Installed, name)
		case err != nil:
			return res, err
		case info.Mode()&os.ModeSymlink == 0:
			return res, fmt.Errorf("%s already exists and is not a symlink; not replacing it", link)
		default:
			cur := linkTarget(dir, link)
			if cur == filepath.Clean(src) {
				res.Existing = append(res.Existing, name)
				continue
			}
			if !force {
				return res, fmt.Errorf("%s already links to %s; pass --force to replace it", link, cur)
			}
			if err := os.Remove(link); err != nil {
				return res, err
			}
			if err := os.Symlink(src, link); err != nil {
				return res, fmt.Errorf("link %s: %w", link, err)
			}
			res.Installed = append(res.Installed, name)
		}
	}
	return res, nil
}

// uninstallCLILinks removes only links that point back into bundleDir.
func uninstallCLILinks(bundleDir, dir string) (removed, skipped []string, err error) {
	for _, name := range cliLinkNames {
		link := filepath.Join(dir, name)
		info, lerr := os.Lstat(link)
		if errors.Is(lerr, os.ErrNotExist) {
			continue
		}
		if lerr != nil {
			return removed, skipped, lerr
		}
		if info.Mode()&os.ModeSymlink == 0 || linkTarget(dir, link) != filepath.Clean(filepath.Join(bundleDir, name)) {
			skipped = append(skipped, name)
			continue
		}
		if rerr := os.Remove(link); rerr != nil {
			return removed, skipped, rerr
		}
		removed = append(removed, name)
	}
	return removed, skipped, nil
}

// installCLI runs an install for the given dir (empty selects the default) and
// returns a human-readable report.
func installCLI(explicitDir string, force bool) (string, error) {
	bundle, err := bundleBinaryDir()
	if err != nil {
		return "", err
	}
	if inTranslocation(bundle) {
		return "", errors.New("term is running from a quarantined location; move term.app to /Applications first")
	}
	dir, err := chooseCLIDir(explicitDir, usrLocalWritable("/usr/local/bin"), homeDir())
	if err != nil {
		return "", err
	}
	if !dirExists(dir) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create %s: %w", dir, err)
		}
	}
	res, err := installCLILinks(bundle, dir, force)
	if err != nil {
		return "", err
	}
	return res.String() + pathHint(res), nil
}

// usrLocalWritable reports whether dir exists and this user can write to it.
func usrLocalWritable(dir string) bool {
	if !dirExists(dir) {
		return false
	}
	f, err := os.CreateTemp(dir, ".term-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func dirExists(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// String renders the install report.
func (r cliLinkResult) String() string {
	var b strings.Builder
	for _, name := range r.Installed {
		fmt.Fprintf(&b, "linked %s/%s\n", r.Dir, name)
	}
	for _, name := range r.Existing {
		fmt.Fprintf(&b, "already linked %s/%s\n", r.Dir, name)
	}
	return b.String()
}

// pathHint explains how to put dir on PATH when it is not there yet.
func pathHint(r cliLinkResult) string {
	if r.OnPath {
		return ""
	}
	return "add this to ~/.zshrc, then open a new terminal:\n  export PATH=\"" + r.Dir + ":$PATH\"\n"
}

// runInstallCLI implements `term install-cli`.
func runInstallCLI(args []string) error {
	fs := flag.NewFlagSet("install-cli", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "target directory (default: /usr/local/bin if writable, else ~/.local/bin)")
	force := fs.Bool("force", false, "replace a different existing symlink")
	if err := fs.Parse(args); err != nil {
		return err
	}
	msg, err := installCLI(*dir, *force)
	if err != nil {
		return err
	}
	fmt.Print(msg)
	return nil
}

// runUninstallCLI implements `term uninstall-cli`.
func runUninstallCLI(args []string) error {
	fs := flag.NewFlagSet("uninstall-cli", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dir := fs.String("dir", "", "target directory (default: /usr/local/bin if writable, else ~/.local/bin)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	bundle, err := bundleBinaryDir()
	if err != nil {
		return err
	}
	target, err := chooseCLIDir(*dir, usrLocalWritable("/usr/local/bin"), homeDir())
	if err != nil {
		return err
	}
	removed, skipped, err := uninstallCLILinks(bundle, target)
	if err != nil {
		return err
	}
	for _, name := range removed {
		fmt.Printf("removed %s/%s\n", target, name)
	}
	for _, name := range skipped {
		fmt.Printf("left %s/%s (not a link to this term)\n", target, name)
	}
	return nil
}

// installCLIFromMenu is the app-menu action: install into the default
// directory and report the outcome in a dialog.
func installCLIFromMenu() {
	msg, err := installCLI("", false)
	if err != nil {
		_ = platform.Alert("term — command line tool", err.Error())
		return
	}
	_ = platform.Alert("term — command line tool", msg)
}
