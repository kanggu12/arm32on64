package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Package is what Android's package manager says of an installed app.
type Package struct {
	Name        string
	VersionCode int64
	VersionName string
	TargetSDK   int
	CodePath    string // the folder its APKs are in; on Android 4 the APK itself
	ABI         string // the native code Android runs it with, "" for an app without any, and AnyABI where Android does not say
	System      bool   // it came with the phone
	Backup      bool   // it lets Android back its data up
	Stopped     bool   // it was never started, or somebody stopped it: Android leaves it out of backups until it is started
	// Signatures are what Android says of the certificates it is signed with: of each, Java's Arrays.hashCode of its bytes
	// in hex (SignatureHash), as dumpsys prints them. Empty where Android does not say.
	Signatures []string
	libs       string // the folder of its native libraries, where Android says no ABI: on Android 4
}

// signaturesLine is what dumpsys says of an app's certificates: "PackageSignatures{5c6547c [b2d95fc0]}" up to Android 8,
// "PackageSignatures{5c6547c version:3, signatures:[b2d95fc0], past signatures:[]}" since Android 9.
var signaturesLine = regexp.MustCompile(`^PackageSignatures\{[0-9a-f]+ (?:version:\d+, signatures:)?\[([0-9a-f, ]*)\]`)

// SignatureHash is how dumpsys names a certificate: Java's Arrays.hashCode of its bytes, in hex.
func SignatureHash(der []byte) string {
	h := int32(1)
	for _, b := range der {
		// Java's bytes are signed, and its ints wrap round.
		h = 31*h + int32(int8(b))
	}
	return strconv.FormatUint(uint64(uint32(h)), 16)
}

// The lines of `dumpsys package` that Package is read from. They have been the same since Android 4.
var (
	packageLine = regexp.MustCompile(`^  Package \[([A-Za-z0-9_.]+)\]`)
	versionCode = regexp.MustCompile(`\bversionCode=([0-9]+)`)
	targetSDK   = regexp.MustCompile(`\btargetSdk=([0-9]+)`)
)

// parsePackages reads what dumpsys package prints, for the user given.
func parsePackages(out string, user int) []Package {
	var pkgs []Package
	ours := false
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		// The sections start at the line's first column. Only one has the installed packages: another one has the older
		// versions that a system app's update hides.
		if line != "" && line[0] != ' ' {
			ours = line == "Packages:"
			continue
		}
		if !ours {
			continue
		}
		if m := packageLine.FindStringSubmatch(line); m != nil {
			pkgs = append(pkgs, Package{Name: m[1]})
			continue
		}
		if len(pkgs) == 0 {
			continue
		}
		p, text := &pkgs[len(pkgs)-1], strings.TrimSpace(line)
		switch key, value, _ := strings.Cut(text, "="); key {
		case "codePath":
			p.CodePath = value
		case "primaryCpuAbi":
			if value != "null" {
				p.ABI = value
			}
		case "nativeLibraryPath":
			p.libs = value
		case "versionName":
			p.VersionName = value
		case "versionCode":
			if m := versionCode.FindStringSubmatch(text); m != nil {
				p.VersionCode, _ = strconv.ParseInt(m[1], 10, 64)
			}
			if m := targetSDK.FindStringSubmatch(text); m != nil {
				p.TargetSDK, _ = strconv.Atoi(m[1])
			}
		case "signatures":
			if m := signaturesLine.FindStringSubmatch(value); m != nil && p.Signatures == nil {
				p.Signatures = []string{}
				for _, h := range strings.Split(m[1], ", ") {
					if h != "" {
						p.Signatures = append(p.Signatures, h)
					}
				}
			}
		case "flags", "pkgFlags":
			// "[ SYSTEM HAS_CODE ALLOW_BACKUP ]"
			for _, flag := range strings.Fields(value) {
				p.System = p.System || flag == "SYSTEM"
				p.Backup = p.Backup || flag == "ALLOW_BACKUP"
			}
		default:
			// "User 0: ceDataInode=1 installed=true hidden=false stopped=false ..."
			if strings.HasPrefix(text, fmt.Sprintf("User %d:", user)) {
				p.Stopped = strings.Contains(text, " stopped=true")
			}
		}
	}
	return pkgs
}

// User is the number of the user who is at the device now, 0 where Android has no word for it.
func (c *Client) User(ctx context.Context, serial string) int {
	out, err := c.Shell(ctx, serial, "am get-current-user")
	n, notANumber := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || notANumber != nil {
		return 0
	}
	return n
}

// PackageInfo is what the package manager says of one app, and false when the user at the device does not have it.
func (c *Client) PackageInfo(ctx context.Context, serial, pkg string) (Package, bool, error) {
	there, err := c.Installed(ctx, serial, pkg)
	if err != nil || !there {
		return Package{}, false, err
	}
	out, err := c.Shell(ctx, serial, "dumpsys package "+pkg)
	if err != nil {
		return Package{}, false, err
	}
	for _, p := range parsePackages(out, c.User(ctx, serial)) {
		if p.Name == pkg {
			return p, true, nil
		}
	}
	return Package{}, false, fmt.Errorf("%s says nothing of %s", serial, pkg)
}

// PackageOnDevice is what the package manager says of one app that any user of the device has, and false when none has
// it: an app's signature is the same for all of them, and an update goes to all of them.
func (c *Client) PackageOnDevice(ctx context.Context, serial, pkg string) (Package, bool, error) {
	if err := CheckPackage(pkg); err != nil {
		return Package{}, false, err
	}
	out, err := c.Shell(ctx, serial, "dumpsys package "+pkg)
	if err != nil {
		return Package{}, false, err
	}
	for _, p := range parsePackages(out, c.User(ctx, serial)) {
		if p.Name == pkg {
			return p, true, nil
		}
	}
	return Package{}, false, nil
}

// PackageInfos is the same for every app of the user at the device.
func (c *Client) PackageInfos(ctx context.Context, serial string) ([]Package, error) {
	mine, err := c.Packages(ctx, serial, "")
	if err != nil {
		return nil, err
	}
	out, err := c.Shell(ctx, serial, "dumpsys package packages")
	if err != nil {
		return nil, err
	}
	var pkgs []Package
	for _, p := range parsePackages(out, c.User(ctx, serial)) {
		if mine[p.Name] {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs, c.findNative(ctx, serial, pkgs)
}

// AnyABI is the ABI of an app with native code on Android 4, which does not say of which kind it is.
const AnyABI = "any"

// longCommand is how long a command for the device's shell gets: adb on Android 6 and older takes 4096 bytes at most.
const longCommand = 3000

// findNative gives the apps that have native code AnyABI where Android 4 does not tell them from the others: it unpacks
// each app's libraries into a folder of the app's own.
func (c *Client) findNative(ctx context.Context, serial string, pkgs []Package) error {
	at := map[string]int{}
	var folders []string
	for i, p := range pkgs {
		if p.libs != "" && p.ABI == "" && !p.System {
			at[p.libs] = i
			folders = append(folders, p.libs)
		}
	}
	for len(folders) > 0 {
		var cmd strings.Builder
		cmd.WriteString("for d in")
		for len(folders) > 0 && cmd.Len() < longCommand-len(folders[0]) {
			cmd.WriteString(" " + Quote(folders[0]))
			folders = folders[1:]
		}
		// Each folder that has a file in it.
		cmd.WriteString(`; do for f in "$d"/*; do [ -f "$f" ] && echo "$d"; break; done; done; true`)
		out, err := c.Shell(ctx, serial, cmd.String())
		if err != nil {
			return err
		}
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
			if i, ok := at[line]; ok {
				pkgs[i].ABI = AnyABI
			}
		}
	}
	return nil
}

// Stat is a file on a device.
type Stat struct {
	Path string
	Size int64
}

// lsLine is a file in a list of `ls -l`: its size comes right before its date, with more or fewer columns in between on
// each Android. Folders and links start with another letter than a dash.
var lsLine = regexp.MustCompile(`^-\S+\s.*?\s(\d+)\s+(?:\d{4}-\d\d-\d\d|[A-Z][a-z]{2}\s+\d+)\s+\S+\s+(.+)$`)

// APKs lists the APKs of an installed app, the base first, with their sizes.
func (c *Client) APKs(ctx context.Context, serial, pkg string) ([]Stat, error) {
	if err := CheckPackage(pkg); err != nil {
		return nil, err
	}
	out, err := c.Shell(ctx, serial, "pm path "+pkg)
	if err != nil {
		return nil, err
	}
	var files []Stat
	list := "ls -l"
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if apk, ok := strings.CutPrefix(strings.TrimSpace(line), "package:"); ok {
			files = append(files, Stat{Path: apk, Size: -1})
			list += " " + Quote(apk)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s does not say where the APKs of %s are", serial, pkg)
	}
	if out, err = c.Shell(ctx, serial, list); err != nil {
		return nil, err
	}
	// By the last part of the path: Android 4 leaves the rest out.
	for _, s := range parseList(out) {
		for i := range files {
			if path.Base(files[i].Path) == path.Base(s.Path) {
				files[i].Size = s.Size
			}
		}
	}
	for _, f := range files {
		if f.Size < 0 {
			return nil, fmt.Errorf("%s does not say how large %s is", serial, f.Path)
		}
	}
	return files, nil
}

// parseList reads the files in what `ls -l` prints.
func parseList(out string) []Stat {
	var files []Stat
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if m := lsLine.FindStringSubmatch(line); m != nil {
			size, _ := strconv.ParseInt(m[1], 10, 64)
			files = append(files, Stat{m[2], size})
		}
	}
	return files
}

// What the shell may say of a folder instead of what is in it.
var (
	ErrNoFolder = errors.New("the folder is not there")
	ErrKept     = errors.New("Android keeps the folder from adb")
)

// List lists the files right in a folder on the device. The error is ErrNoFolder when there is none, and ErrKept when
// there is one that the shell may not look into, as Android 11 has it with the folders of apps in the shared storage.
func (c *Client) List(ctx context.Context, serial, dir string) ([]Stat, error) {
	// The mark after it: old adb gives no status, and old Android ends with 0 after a failure too.
	out, err := c.Shell(ctx, serial, "ls -d "+Quote(dir)+" 2>&1; echo //; ls -l "+Quote(dir+"/")+" 2>&1; echo //")
	if err != nil {
		return nil, err
	}
	there, inside, ok := strings.Cut(strings.ReplaceAll(out, "\r", ""), "//\n")
	if !ok {
		return nil, fmt.Errorf("%s does not list %s", serial, dir)
	}
	if strings.Contains(there, "No such file") {
		return nil, ErrNoFolder
	}
	if strings.Contains(inside, "ermission denied") {
		return nil, ErrKept
	}
	files := parseList(inside)
	for i := range files {
		files[i].Path = dir + "/" + files[i].Path
	}
	return files, nil
}

// ReadFile gives a file on the device to read, as a stream: through a file in the folder work on a device before
// Android 5, whose adb has no raw one. read is told when it ends; what it does not take is an error.
func (c *Client) ReadFile(ctx context.Context, serial string, sdk int, file Stat, work string, read func(io.Reader) error) error {
	if sdk < 21 {
		local := filepath.Join(work, "pulled")
		defer os.Remove(local)
		if err := c.Pull(ctx, serial, file.Path, local); err != nil {
			return err
		}
		f, err := os.Open(local)
		if err != nil {
			return err
		}
		defer f.Close()
		return read(f)
	}
	return c.ReadOut(ctx, serial, "cat "+Quote(file.Path), path.Base(file.Path), file.Size, read)
}

// count counts what is read through it.
type count struct {
	r io.Reader
	n int64
}

func (c *count) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// ReadOut gives the raw output of a command on the device to read, which is a file of that name and size.
func (c *Client) ReadOut(ctx context.Context, serial, command, name string, size int64, read func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out, in := io.Pipe()
	ran := make(chan error, 1)
	go func() {
		err := c.ExecOut(ctx, serial, command, in)
		in.CloseWithError(err)
		ran <- err
	}()
	n := &count{r: out}
	err := read(n)
	// What the device says of a failure comes as the file's bytes.
	if err == nil && n.n != size {
		err = fmt.Errorf("%s gave %d of the %d bytes of %s", serial, n.n, size, name)
	}
	// A reader that stopped early ends the command: nothing takes the rest.
	if err != nil {
		cancel()
	}
	out.CloseWithError(err)
	if rerr := <-ran; err == nil {
		err = rerr
	}
	return err
}

// File is a file on a device, read where it is needed: an APK of a gigabyte says what it is in a few of its blocks.
type File struct {
	ctx          context.Context
	c            *Client
	serial, path string
	how          string // adb's command that gives the file's bytes
	size         int64

	mu     sync.Mutex
	blocks map[int64][]byte // what was read, by block number
}

// fileBlock is how much of a file is read at once: a question to the device takes its time whatever its size.
const fileBlock = 256 << 10

// OpenFile gives a file on a device to read from. The context ends its reads too.
func (c *Client) OpenFile(ctx context.Context, serial string, sdk int, file Stat) *File {
	f := &File{ctx: ctx, c: c, serial: serial, how: "exec-out", path: file.Path, size: file.Size, blocks: map[int64][]byte{}}
	if sdk < 21 {
		f.how = "shell"
	}
	return f
}

// block reads one block, or finds it read.
func (f *File) block(n int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.blocks[n]; ok {
		return b, nil
	}
	var out bytes.Buffer
	cmd := fmt.Sprintf("dd if=%s bs=%d skip=%d count=1 2>/dev/null", Quote(f.path), fileBlock, n)
	if _, err := f.c.runIO(f.ctx, f.serial, nil, &out, f.how, cmd); err != nil {
		return nil, err
	}
	b, want := out.Bytes(), int(min(fileBlock, f.size-n*fileBlock))
	// Android 4 has no exec-out, and a terminal on the way writes each line's end as two bytes. Taking one out of every
	// such pair gives back what was there, once for each terminal: the size says when it is done.
	for len(b) > want && f.how == "shell" {
		less := bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		if len(less) == len(b) {
			break
		}
		b = less
	}
	if len(b) != want {
		return nil, fmt.Errorf("%s gave %d of %d bytes of %s", f.serial, len(b), want, f.path)
	}
	f.blocks[n] = b
	return b, nil
}

// ReadAt reads from the file.
func (f *File) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		at := off + int64(n)
		if at >= f.size {
			return n, io.EOF
		}
		b, err := f.block(at / fileBlock)
		if err != nil {
			return n, err
		}
		n += copy(p[n:], b[at%fileBlock:])
	}
	return n, nil
}
