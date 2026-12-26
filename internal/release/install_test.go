package release

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The installers are run as people run them, against a release laid out in a folder as GitHub serves one. The program in
// it is a script that says which release it is, so that the tests need no build.

// runs is a program that says which release it is.
const runs = "#!/bin/sh\necho arm32on64 1.2.3\n"

// tarball is a release's archive for Linux: a folder of the archive's name with the program in it.
func tarball(t *testing.T, name, program string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	if err := w.WriteHeader(&tar.Header{Name: name + "/arm32on64", Mode: 0o755, Size: int64(len(program))}); err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(program))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// zipped is the same for Windows. The program keeps its mode, for a PowerShell on Linux to start it.
func zipped(t *testing.T, name, program string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: name + "/arm32on64.exe", Method: zip.Deflate}
	h.SetMode(0o755)
	f, err := w.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(program))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// mirror lays out release 1.2.3 with this program for every system and processor, and returns the folder with its files.
func mirror(t *testing.T, program string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "v1.2.3")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Every system's: the installer picks the one it runs on.
	archives := map[string][]byte{}
	for _, arch := range []string{"x64", "arm64"} {
		name := "arm32on64-1.2.3-linux-" + arch
		archives[name+".tar.gz"] = tarball(t, name, program)
		name = "arm32on64-1.2.3-windows-" + arch
		archives[name+".zip"] = zipped(t, name, program)
	}
	// The sums as sha256sum writes them.
	var sums strings.Builder
	for name, data := range archives {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
	}
	if err := os.WriteFile(filepath.Join(dir, "arm32on64-1.2.3-checksums.txt"), []byte(sums.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	// The installers as the release carries them, with the release written in.
	if out, code := script(t, nil, "installers.sh", "v1.2.3", dir); code != 0 {
		t.Fatalf("installers.sh: %d %s", code, out)
	}
	return dir
}

// from is what an installer needs to take its release from the mirror: the address the version's folder is under.
func from(dir string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Dir(dir))}
	return "ARM32ON64_BASE_URL=" + u.String()
}

// powershell runs a command in PowerShell with these variables and no others, and returns what it printed and its exit
// status.
func powershell(t *testing.T, env []string, command string) (string, int) {
	t.Helper()
	// On Windows the installer would change the PATH of the person who runs the tests.
	if runtime.GOOS != "linux" {
		t.Skip("install.ps1 is run with the PowerShell for Linux here; CI installs with it on Windows")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("no PowerShell (pwsh) to run install.ps1 with")
	}
	return start(t, exec.Command(pwsh, "-NoProfile", "-Command", command), env)
}

// start runs a command with these variables and no others.
func start(t *testing.T, cmd *exec.Cmd, env []string) (string, int) {
	t.Helper()
	// Never nil, which would hand over every variable this test has.
	cmd.Env = append([]string{}, env...)
	out, err := cmd.CombinedOutput()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// install runs a system's installer from the mirror as the Quick start does, from a pipe, with these variables and no
// others, and returns what it printed and its exit status.
func install(t *testing.T, dir, system string, env ...string) (string, int) {
	t.Helper()
	env = append([]string{from(dir)}, env...)
	if system == "windows" {
		// Without the part that puts the folder on the PATH: it is in the registry, which only Windows has.
		b, err := os.ReadFile(filepath.Join(dir, "windows-installer.ps1"))
		if err != nil {
			t.Fatal(err)
		}
		text, _, ok := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n  # The user's PATH gets the folder once")
		if !ok {
			t.Fatal("install.ps1 no longer puts the folder on the PATH as this test expects")
		}
		path := filepath.Join(t.TempDir(), "installer.ps1")
		if err := os.WriteFile(path, []byte(text+"\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return powershell(t, append(env, "INSTALLER="+path), "Get-Content -Raw $env:INSTALLER | Invoke-Expression")
	}
	f, err := os.Open(filepath.Join(dir, system+"-installer.sh"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("sh")
	cmd.Stdin = f
	return start(t, cmd, env)
}

// linuxOnly skips a test of the shell scripts, the installer among them, on any system but Linux: Windows has an
// installer of its own, and the installer stops on any other system.
func linuxOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the shell scripts and linux-installer.sh run on Linux")
	}
}

// installed reports whether the folder holds the program of the mirror.
func installed(t *testing.T, bin, name string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bin, name))
	return err == nil && string(data) == runs
}

// TestInstallerWithFewVariables installs where next to no variables are set, as in a container or a CI step: it ends with
// success, and says what to set where it cannot go on without one.
func TestInstallerWithFewVariables(t *testing.T) {
	linuxOnly(t)
	dir := mirror(t, runs)
	// No SHELL, nor USER, TMPDIR or PATH: the shell finds its tools in the usual folders.
	t.Run("with HOME alone", func(t *testing.T) {
		home := t.TempDir()
		out, code := install(t, dir, "linux", "HOME="+home)
		bin := filepath.Join(home, ".local", "bin")
		if code != 0 || !installed(t, bin, "arm32on64") || !strings.Contains(out, "installed arm32on64 1.2.3 in "+bin) {
			t.Fatalf("exit %d: %s", code, out)
		}
		// With no shell known, the line for any of them. Where sh is bash, as on Fedora, it names the person's shell
		// itself, and the line is the one for that.
		if !regexp.MustCompile(`echo 'export PATH="\$HOME/\.local/bin:\$PATH"' >> ~/\.(profile|bashrc) `).MatchString(out) {
			t.Errorf("no line for the PATH: %s", out)
		}
	})
	t.Run("with a folder named and no HOME", func(t *testing.T) {
		bin := filepath.Join(t.TempDir(), "tools")
		out, code := install(t, dir, "linux", "ARM32ON64_BIN_DIR="+bin)
		if code != 0 || !installed(t, bin, "arm32on64") {
			t.Fatalf("exit %d: %s", code, out)
		}
		// The folder by its whole name: there is no $HOME to write it with.
		if !strings.Contains(out, `export PATH="`+bin+`:$PATH"`) || strings.Contains(out, "$HOME") {
			t.Errorf("the line for the PATH: %s", out)
		}
	})
	t.Run("with nothing", func(t *testing.T) {
		out, code := install(t, dir, "linux")
		if code != 1 || !strings.Contains(out, "HOME is not set: set ARM32ON64_BIN_DIR") {
			t.Errorf("exit %d: %s", code, out)
		}
	})
	t.Run("with a TMPDIR that is not there", func(t *testing.T) {
		out, code := install(t, dir, "linux", "HOME="+t.TempDir(), "TMPDIR="+filepath.Join(dir, "none"))
		if code != 1 || !strings.Contains(out, "set TMPDIR") {
			t.Errorf("exit %d: %s", code, out)
		}
	})
}

// TestInstallerOnMacOSStops runs the Linux installer where uname says Darwin: it says in one line that the builds for
// macOS ended with 0.7.0, and fails before it downloads or writes anything.
func TestInstallerOnMacOSStops(t *testing.T) {
	linuxOnly(t)
	dir := mirror(t, runs)
	tools := t.TempDir()
	// A uname of a Mac on Apple silicon, in front of the real tools.
	write(t, tools, map[string]string{"uname": "#!/bin/sh\ncase \"$1\" in -m) echo arm64 ;; *) echo Darwin ;; esac\n"})
	if err := os.Chmod(filepath.Join(tools, "uname"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	out, code := install(t, dir, "linux", "HOME="+home, "PATH="+tools+":"+os.Getenv("PATH"))
	// The one line, and nothing in the home folder: no program, and no folder for one.
	left, _ := os.ReadDir(home)
	if code != 1 || out != "arm32on64 install: macOS builds ended with 0.7.0: Docker runs newer releases, https://github.com/kanggu12/arm32on64/blob/main/docs/container.md\n" || len(left) != 0 {
		t.Errorf("exit %d, %v: %q", code, left, out)
	}
}

// TestWindowsInstallerWithFewVariables does the same for the Windows installer, as far as PowerShell on Linux runs it.
func TestWindowsInstallerWithFewVariables(t *testing.T) {
	dir := mirror(t, runs)
	t.Run("with a folder named", func(t *testing.T) {
		bin := filepath.Join(t.TempDir(), "tools")
		out, code := install(t, dir, "windows", "HOME="+t.TempDir(), "ARM32ON64_BIN_DIR="+bin)
		if code != 0 || !installed(t, bin, "arm32on64.exe") || !strings.Contains(out, "installed arm32on64 1.2.3 in "+bin) {
			t.Fatalf("exit %d: %s", code, out)
		}
	})
	// .NET knows the folder LOCALAPPDATA names: on Linux, it is ~/.local/share.
	t.Run("with no LOCALAPPDATA", func(t *testing.T) {
		home := t.TempDir()
		local := filepath.Join(home, ".local", "share")
		if err := os.MkdirAll(local, 0o755); err != nil {
			t.Fatal(err)
		}
		out, code := install(t, dir, "windows", "HOME="+home)
		if code != 0 || !installed(t, filepath.Join(local, "Programs", "arm32on64"), "arm32on64.exe") {
			t.Fatalf("exit %d: %s", code, out)
		}
	})
	// A folder that PowerShell cannot make for itself either, as its parent is a file.
	t.Run("with no such folder", func(t *testing.T) {
		out, code := install(t, dir, "windows", "HOME="+t.TempDir(), "XDG_DATA_HOME="+filepath.Join(dir, "windows-installer.ps1", "none"))
		if code != 1 || !strings.Contains(out, "LOCALAPPDATA is not set: set ARM32ON64_BIN_DIR") {
			t.Errorf("exit %d: %s", code, out)
		}
	})
}

// TestInstallerCutOffInstallsNothing runs the installer with its end missing, as when the connection drops while curl
// hands it to sh: no part of it runs, and inside the function, which is nearly all of it, the command fails as well, so
// that a script that installs with it notices.
func TestInstallerCutOffInstallsNothing(t *testing.T) {
	linuxOnly(t)
	dir := mirror(t, runs)
	path := filepath.Join(dir, "linux-installer.sh")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSuffix(string(b), "\n"), "\n")
	// All that does something is between these two lines; the ones above only set names.
	start, end := slices.Index(lines, "main() {\n"), len(lines)-1
	for end > start && lines[end] != "}\n" {
		end--
	}
	if start < 0 || end == start || lines[len(lines)-1] != `main "$@"` {
		t.Fatalf("install.sh is no longer a function that its last line calls: %d, %d", start, end)
	}
	home := t.TempDir()
	for n := start + 1; n <= end; n++ {
		if err := os.WriteFile(path, []byte(strings.Join(lines[:n], "")), 0o755); err != nil {
			t.Fatal(err)
		}
		out, code := install(t, dir, "linux", "HOME="+home)
		// Nothing at all in the folder: no program, and no folder for one.
		left, _ := os.ReadDir(home)
		if code == 0 || strings.Contains(out, "downloading") || len(left) != 0 {
			t.Fatalf("cut off after line %d (%q): exit %d, %v: %s", n, strings.TrimSpace(lines[n-1]), code, left, out)
		}
	}
}

// TestWindowsInstallerCutOffInstallsNothing does the same with the Windows installer, in one PowerShell for all the
// places to cut it off at.
func TestWindowsInstallerCutOffInstallsNothing(t *testing.T) {
	dir := mirror(t, runs)
	bin := filepath.Join(t.TempDir(), "tools")
	out, code := powershell(t, []string{from(dir), "HOME=" + t.TempDir(), "ARM32ON64_BIN_DIR=" + bin, "INSTALLER=" + filepath.Join(dir, "windows-installer.ps1")}, `
$lines = Get-Content $env:INSTALLER
$first = [Array]::IndexOf($lines, '& {')
if ($first -lt 0 -or $lines[-1] -ne '}') { 'install.ps1 is no longer one block'; exit 1 }
$refused = 0
foreach ($n in $first..($lines.Count - 2)) {
  try { $lines[0..$n] -join "`+"`n"+`" | Invoke-Expression } catch [System.Management.Automation.ParseException] { $refused++ }
}
"$refused of $($lines.Count - 1 - $first)"`)
	// Each of them was refused as a script that has no end, before a line of it ran.
	var refused, places int
	if _, err := fmt.Sscanf(out, "%d of %d", &refused, &places); err != nil || code != 0 || refused != places || places < 50 {
		t.Errorf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(bin); !os.IsNotExist(err) {
		t.Errorf("a script cut off made %s: %v", bin, err)
	}
}

// TestInstallerTakesOnlyTheReleasesProgram puts a program in place only when its archive is the one the release's
// checksums are of and it runs: otherwise the one that was there stays, and the installer says why and fails.
func TestInstallerTakesOnlyTheReleasesProgram(t *testing.T) {
	linuxOnly(t)
	takesOnlyTheReleasesProgram(t, "linux", "arm32on64")
}

// TestWindowsInstallerTakesOnlyTheReleasesProgram is the same for the Windows installer.
func TestWindowsInstallerTakesOnlyTheReleasesProgram(t *testing.T) {
	takesOnlyTheReleasesProgram(t, "windows", "arm32on64.exe")
}

// takesOnlyTheReleasesProgram checks it for one system, where the program is the file of that name.
func takesOnlyTheReleasesProgram(t *testing.T, system, file string) {
	const before = "#!/bin/sh\necho the program that was there\n"
	for _, c := range []struct {
		name, program string
		change        func(t *testing.T, dir string) // what happens to the release after its checksums are written
		says          string                         // in what the installer prints
		taken         bool
	}{
		{"the release as it is", runs, nil, "installed arm32on64 1.2.3 in ", true},
		{"an archive that was changed", runs, func(t *testing.T, dir string) {
			// Whole archives with another program, as someone who can change the files would put there.
			for _, arch := range []string{"x64", "arm64"} {
				write(t, dir, map[string]string{
					"arm32on64-1.2.3-linux-" + arch + ".tar.gz": string(tarball(t, "arm32on64-1.2.3-linux-"+arch, runs+"# changed\n")),
					"arm32on64-1.2.3-windows-" + arch + ".zip":  string(zipped(t, "arm32on64-1.2.3-windows-"+arch, runs+"# changed\n")),
				})
			}
		}, "checksum mismatch for arm32on64-1.2.3-", false},
		{"an archive the checksums do not name", runs, func(t *testing.T, dir string) {
			write(t, dir, map[string]string{"arm32on64-1.2.3-checksums.txt": ""})
		}, "is not in arm32on64-1.2.3-checksums.txt", false},
		{"a program that does not run", "#!/bin/sh\nexit 3\n", nil, "does not run", false},
	} {
		t.Run(system+" with "+c.name, func(t *testing.T) {
			dir := mirror(t, c.program)
			if c.change != nil {
				c.change(t, dir)
			}
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, file), []byte(before), 0o755); err != nil {
				t.Fatal(err)
			}
			out, code := install(t, dir, system, "HOME="+t.TempDir(), "ARM32ON64_BIN_DIR="+bin)
			if (code == 0) != c.taken || !strings.Contains(out, c.says) {
				t.Errorf("exit %d: %s", code, out)
			}
			want := before
			if c.taken {
				want = runs
			}
			// The one program, and nothing left beside it.
			files, _ := os.ReadDir(bin)
			if got, err := os.ReadFile(filepath.Join(bin, file)); err != nil || string(got) != want || len(files) != 1 {
				t.Errorf("the folder has %v with the program %q: %v", files, got, err)
			}
		})
	}
}

// TestInstallerAsksForHTTPSAlone has everything from GitHub fetched over HTTPS, redirects too, and with a TLS that can be
// trusted: a checksum that came another way says nothing of the archive beside it. A stand-in for curl writes down how it
// was called, and gives the mirror's files.
func TestInstallerAsksForHTTPSAlone(t *testing.T) {
	linuxOnly(t)
	dir := mirror(t, runs)
	tools := t.TempDir()
	calls := filepath.Join(tools, "calls")
	write(t, tools, map[string]string{"curl": `#!/bin/sh
echo "$*" >> "$CALLS"
while [ $# -gt 1 ]; do
  [ "$1" = -o ] && to=$2
  shift
done
case "$1" in
  */releases/latest) echo https://github.com/kanggu12/arm32on64/releases/tag/v1.2.3 ;;
  *) cp "$MIRROR/${1##*/}" "$to" ;;
esac
`})
	if err := os.Chmod(filepath.Join(tools, "curl"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The repository's own copy, which first asks which release is the latest.
	out, code := start(t, exec.Command("sh", filepath.Join("..", "..", "scripts", "install.sh")),
		[]string{"HOME=" + t.TempDir(), "PATH=" + tools + ":" + os.Getenv("PATH"), "CALLS=" + calls, "MIRROR=" + dir})
	if code != 0 || !strings.Contains(out, "installed arm32on64 1.2.3") {
		t.Fatalf("exit %d: %s", code, out)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	asked := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(asked) != 3 {
		t.Errorf("curl was called %d times, want for the latest release, the archive and the checksums: %q", len(asked), asked)
	}
	for _, a := range asked {
		for _, want := range []string{"--proto =https ", "--proto-redir =https ", "--tlsv1.2 ", " https://github.com/kanggu12/arm32on64/releases/"} {
			if !strings.Contains(a, want) {
				t.Errorf("curl %s: no %q", a, strings.TrimSpace(want))
			}
		}
	}
}
