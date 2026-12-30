package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/pflag"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

// The API reads a license whose term has not begun as `expired`, beside the
// `starts` that says otherwise, so the term column has to look at both.
func TestLicenseTerm(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	day := func(s string) *time.Time {
		d, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	for _, c := range []struct {
		name string
		d    vpndetection.Database
		want string
	}{
		{"never bought", vpndetection.Database{Standing: vpndetection.StandingUnlicensed}, ""},
		{"not started", vpndetection.Database{Standing: vpndetection.StandingExpired,
			Starts: day("2026-11-01"), Expires: day("2027-11-01")}, "starts 2026-11-01"},
		{"ended", vpndetection.Database{Standing: vpndetection.StandingExpired,
			Starts: day("2025-10-01"), Expires: day("2026-10-01")}, "lapsed"},
		{"hard stop", vpndetection.Database{Standing: vpndetection.StandingLicensed, InTerm: true,
			Starts: day("2026-01-01"), Expires: day("2027-01-01")}, "until 2027-01-01"},
		{"rolling", vpndetection.Database{Standing: vpndetection.StandingLicensed, InTerm: true,
			Starts: day("2026-01-01"), RenewsAt: day("2027-01-01")}, "renews 2027-01-01"},
		{"no term", vpndetection.Database{Standing: vpndetection.StandingLicensed, InTerm: true,
			Starts: day("2026-01-01")}, ""},
	} {
		if got := licenseTerm(c.d, now); got != c.want {
			t.Errorf("%s: licenseTerm = %q, want %q", c.name, got, c.want)
		}
	}
}

// A database API whose live build moves on cue: Checksums answers sums[0] until published, then sums[1], and
// Download writes file, then runs onDownload, as a build published during the transfer would. Once refused
// is set, Checksums fails with it, and Download with failed, once file is written.
type fakeFiles struct {
	file       []byte
	sums       []string
	published  bool
	refused    error
	failed     error
	onDownload func(f *fakeFiles)
}

func (f *fakeFiles) Download(_ context.Context, _ string, _ vpndetection.Format, dst io.Writer) (int64, error) {
	n, err := dst.Write(f.file)
	if err == nil {
		err = f.failed
	}
	if f.onDownload != nil {
		f.onDownload(f)
	}
	return int64(n), err
}

func (f *fakeFiles) Checksums(context.Context, string, vpndetection.Format) (*vpndetection.Checksums, error) {
	if f.refused != nil {
		return nil, f.refused
	}
	if f.published {
		return &vpndetection.Checksums{SHA256: f.sums[1]}, nil
	}
	return &vpndetection.Checksums{SHA256: f.sums[0]}, nil
}

func sum256(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// The download is of the build live when it starts; a build published during it moves the checksum on.
func TestDownloadVerifiesAgainstTheChecksumTakenBeforeIt(t *testing.T) {
	a, b := []byte("build a"), []byte("build b")
	f := &fakeFiles{
		file: a, sums: []string{sum256(a), sum256(b)},
		onDownload: func(f *fakeFiles) { f.published = true },
	}
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err != nil {
		t.Fatalf("a good file read as bad: %v", err)
	}
	holdsOnly(t, filepath.Dir(out), "x.csv.gz", a)
}

// A build published between the checksum and the download's start: the download is of it, and the checksum
// asked once more names it.
func TestDownloadAsksAgainWhenABuildWentLiveBeforeItStarted(t *testing.T) {
	a, b := []byte("build a"), []byte("build b")
	f := &fakeFiles{
		file: b, sums: []string{sum256(a), sum256(b)},
		onDownload: func(f *fakeFiles) { f.published = true },
	}
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err != nil {
		t.Fatalf("the newer build's file read as bad: %v", err)
	}
}

// The file already there is somebody's last good copy, so a refused download must not have replaced it.
func TestDownloadRefusesAFileNoChecksumDescribes(t *testing.T) {
	a := []byte("build a")
	f := &fakeFiles{file: []byte("corrupt"), sums: []string{sum256(a), sum256(a)}}
	dir := t.TempDir()
	out := filepath.Join(dir, "x.csv.gz")
	if err := os.WriteFile(out, a, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err == nil {
		t.Fatal("a file no checksum describes passed")
	}
	holdsOnly(t, dir, "x.csv.gz", a)

	// Unverified by request, it goes into place as it came.
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, true); err != nil {
		t.Fatal(err)
	}
	holdsOnly(t, dir, "x.csv.gz", f.file)
}

// A digest that differs is not yet a bad file: a newer build's does too, and only the checksum asked once
// more tells them apart. When that call fails, or names no checksum, the download is kept, and the old file is
// left alone.
func TestDownloadIsKeptWhenAskingAgainSaysNothing(t *testing.T) {
	a, b := []byte("build a"), []byte("build b")
	for reason, onDownload := range map[string]func(f *fakeFiles){
		"connection reset":  func(f *fakeFiles) { f.refused = errors.New("connection reset") },
		"none is published": func(f *fakeFiles) { f.published = true },
	} {
		f := &fakeFiles{file: b, sums: []string{sum256(a), ""}, onDownload: onDownload}
		out := filepath.Join(t.TempDir(), "x.csv.gz")
		if err := os.WriteFile(out, a, 0o644); err != nil {
			t.Fatal(err)
		}
		err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
		if err == nil {
			t.Fatalf("%s: a download nothing vouches for passed", reason)
		}
		for _, want := range []string{reason, out + ".unchecked"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error was %q, want it to name %q", err, want)
			}
		}
		for path, want := range map[string][]byte{out: a, out + ".unchecked": b} {
			if got, err := os.ReadFile(path); err != nil || string(got) != string(want) {
				t.Errorf("%s: %s holds %q (%v), want %q", reason, path, got, err, want)
			}
		}
	}
}

// Two runs downloading to one file, a nightly job's and one started by hand: the second is refused, whether or
// not either checks its file, and the first is what it would be alone.
func TestDownloadIsRefusedWhileAnotherWritesTheFile(t *testing.T) {
	for _, noVerify := range []bool{false, true} {
		a := []byte("build a")
		out := filepath.Join(t.TempDir(), "x.csv.gz")
		other := &fakeFiles{file: []byte("cut sho"), sums: []string{sum256(a)}}
		f := &fakeFiles{file: a, sums: []string{sum256(a)}, onDownload: func(*fakeFiles) {
			for _, unchecked := range []bool{false, true} {
				err := dbDownload(context.Background(), other, "x_v1", "csvgz", out, false, unchecked)
				if err == nil || !strings.Contains(err.Error(), "another download to "+out) {
					t.Errorf("the second run ended with %v, want it refused", err)
				}
			}
		}}
		if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, noVerify); err != nil {
			t.Fatal(err)
		}
		holdsOnly(t, filepath.Dir(out), "x.csv.gz", a)
	}
}

// Many runs at once, each with a file of its own: whichever finish, the file in place is one run's whole.
func TestDownloadsAtOnceNeverMixTheirBytes(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	var done atomic.Int64
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			own := bytes.Repeat([]byte{byte('a' + i)}, 1000*(i+1))
			for range 10 {
				f := &fakeFiles{file: own, sums: []string{sum256(own)}}
				err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
				if err == nil {
					done.Add(1)
				} else if runtime.GOOS != "windows" && !strings.Contains(err.Error(), "ther download") {
					t.Error(err)
				}
				if got, err := os.ReadFile(out); err == nil && len(got) != 1000*int(got[0]-'a'+1) {
					t.Errorf("%d bytes of %q in place, want one run's whole file", len(got), got[0])
				}
			}
		})
	}
	wg.Wait()
	if done.Load() == 0 {
		t.Error("no download finished")
	}
}

// A run can open the file just before the run holding it moves it into place. Locking that one next, it would
// write into the finished download, so the file a run gets is always the one still waiting to be checked.
func TestTheFileARunHoldsIsNeverOneInPlace(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 2000 {
				file, err := openPart(out)
				if err != nil {
					continue
				}
				if !stillAt(file, out+".part") {
					t.Error("a run holds a file that was moved into place")
				}
				_ = rename(file.Name(), out)
				_ = file.Close()
			}
		})
	}
	wg.Wait()
}

// A download that breaks off leaves the old file alone, and the one an earlier run kept unchecked, and nothing
// of its own. The next good one goes into place whole, over what a killed run left.
func TestAFailedDownloadLeavesTheOldFiles(t *testing.T) {
	a, b := []byte("build a"), []byte("build b")
	for _, noVerify := range []bool{false, true} {
		out := filepath.Join(t.TempDir(), "x.csv.gz")
		kept := map[string][]byte{out: a, out + ".unchecked": []byte("kept, and whole")}
		for path, body := range kept {
			if err := os.WriteFile(path, body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, arrived := range []string{"cut sho", ""} {
			f := &fakeFiles{file: []byte(arrived), sums: []string{sum256(a)}, failed: errors.New("connection reset")}
			if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, noVerify); err == nil {
				t.Error("a failed download passed")
			}
		}
		if _, err := os.Stat(out + ".part"); !os.IsNotExist(err) {
			t.Errorf("a failed download left its file: %v", err)
		}

		if err := os.WriteFile(out+".part", []byte("longer than the next build"), 0o644); err != nil {
			t.Fatal(err)
		}
		f := &fakeFiles{file: b, sums: []string{sum256(b)}}
		if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, noVerify); err != nil {
			t.Fatal(err)
		}
		kept[out] = b
		for path, want := range kept {
			if got, err := os.ReadFile(path); err != nil || string(got) != string(want) {
				t.Errorf("%s holds %q (%v), want %q", path, got, err, want)
			}
		}
	}
}

// In a folder others write to, a link under the name a download arrives in must not have it write over what
// the link names.
func TestDownloadFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	out, theirs := filepath.Join(dir, "x.csv.gz"), filepath.Join(dir, "theirs")
	if err := os.WriteFile(theirs, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(theirs, out+".part"); err != nil {
		t.Skip(err)
	}
	f := &fakeFiles{file: []byte("build a"), sums: []string{sum256([]byte("build a"))}}
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err == nil {
		t.Error("a download through a link passed")
	}
	if got, err := os.ReadFile(theirs); err != nil || string(got) != "theirs" {
		t.Errorf("the linked file holds %q (%v)", got, err)
	}

	// Nor create what it names.
	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err == nil {
		t.Error("a download through a link to nothing passed")
	}
	if _, err := os.Lstat(theirs); !os.IsNotExist(err) {
		t.Errorf("a refused download created what the link names: %v", err)
	}
}

// A whole file that cannot go into place, as over one that is open on Windows, is kept where the next run,
// which can fail, does not write.
func TestADownloadThatCannotMoveIsKept(t *testing.T) {
	a := []byte("build a")
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	if err := os.MkdirAll(filepath.Join(out, "full"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeFiles{file: a, sums: []string{sum256(a)}}
	err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
	if err == nil || !strings.Contains(err.Error(), "it is at "+out+".unchecked") {
		t.Errorf("ended with %v, want it to say where the file is", err)
	}
	f = &fakeFiles{sums: []string{sum256(a)}, failed: errors.New("connection refused")}
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err == nil {
		t.Error("a failed download passed")
	}
	if got, err := os.ReadFile(out + ".unchecked"); err != nil || string(got) != string(a) {
		t.Errorf("the kept file holds %q (%v), want %q", got, err, a)
	}
}

// When .unchecked is blocked too, keep moves the download to another free name
// so the next run does not truncate it, and warns if every move fails.
func TestADownloadFallsBackWhenUncheckedIsBlocked(t *testing.T) {
	a := []byte("build a")
	out := filepath.Join(t.TempDir(), "x.csv.gz")
	for _, blocked := range []string{out, out + ".unchecked"} {
		if err := os.MkdirAll(filepath.Join(blocked, "full"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeFiles{file: a, sums: []string{sum256(a)}}
	err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
	wantPath := out + ".unchecked.1"
	if err == nil || !strings.Contains(err.Error(), "it is at "+wantPath) {
		t.Fatalf("ended with %v, want it to say it is at %s", err, wantPath)
	}
	f = &fakeFiles{sums: []string{sum256(a)}, failed: errors.New("connection refused")}
	if err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false); err == nil {
		t.Error("a failed download passed")
	}
	if got, err := os.ReadFile(wantPath); err != nil || string(got) != string(a) {
		t.Errorf("the kept file at %s holds %q (%v), want %q", wantPath, got, err, a)
	}

	// When no fallback name is free either, the message says the next download will overwrite .part.
	out2 := filepath.Join(t.TempDir(), "y.csv.gz")
	for _, blocked := range []string{out2, out2 + ".unchecked"} {
		if err := os.MkdirAll(filepath.Join(blocked, "full"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 100; i++ {
		if err := os.WriteFile(fmt.Sprintf("%s.unchecked.%d", out2, i), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f = &fakeFiles{file: a, sums: []string{sum256(a)}}
	err = dbDownload(context.Background(), f, "x_v1", "csvgz", out2, false, false)
	if err == nil || !strings.Contains(err.Error(), out2+".part") || !strings.Contains(err.Error(), "will overwrite it") {
		t.Errorf("ended with %v, want it to warn that the next download will overwrite %s.part", err, out2)
	}
}

// A hard link at the .part path would have Truncate empty the linked file, so
// openPart refuses any file with more than one link.
func TestDownloadRefusesAHardLink(t *testing.T) {
	dir := t.TempDir()
	out, theirs := filepath.Join(dir, "x.csv.gz"), filepath.Join(dir, "theirs")
	if err := os.WriteFile(theirs, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(theirs, out+".part"); err != nil {
		t.Skip(err)
	}
	f := &fakeFiles{file: []byte("build a"), sums: []string{sum256([]byte("build a"))}}
	err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
	if err == nil || !strings.Contains(err.Error(), "more than one link") {
		t.Fatalf("download through a hard link ended with %v, want a refusal", err)
	}
	if got, err := os.ReadFile(theirs); err != nil || string(got) != "theirs" {
		t.Errorf("the hard-linked file holds %q (%v), want it untouched", got, err)
	}
}

// In a shared folder, a pre-created .part owned by another account can still be
// rewritten by its owner after verification, so openPart refuses it.
func TestDownloadRefusesAnotherOwnersPart(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("needs root on Unix to create a file owned by another account")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "x.csv.gz")
	if err := os.WriteFile(out+".part", []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(out+".part", 65534, 65534); err != nil {
		t.Fatal(err)
	}
	f := &fakeFiles{file: []byte("build a"), sums: []string{sum256([]byte("build a"))}}
	err := dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
	if err == nil || !strings.Contains(err.Error(), "another account") {
		t.Fatalf("download into another account's .part ended with %v, want a refusal", err)
	}
	if got, err := os.ReadFile(out + ".part"); err != nil || string(got) != "theirs" {
		t.Errorf("the other account's file holds %q (%v), want it untouched", got, err)
	}
}

// While another account holds the lock on .part in a shared folder, report that
// a download is still running instead of telling the caller to remove it.
func TestLockedPartOfAnotherOwnerReportsStillRunning(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("needs root on Unix to lock a file owned by another account")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "x.csv.gz")
	part := out + ".part"
	if err := os.WriteFile(part, []byte("in progress"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(part, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	holder, err := os.OpenFile(part, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if locked, err := tryLock(holder); err != nil || !locked {
		t.Fatalf("tryLock(holder) = %v, %v", locked, err)
	}

	f := &fakeFiles{file: []byte("build a"), sums: []string{sum256([]byte("build a"))}}
	err = dbDownload(context.Background(), f, "x_v1", "csvgz", out, false, false)
	if err == nil || !strings.Contains(err.Error(), "another download to "+out) {
		t.Fatalf("ended with %v, want still-running refusal", err)
	}
}

// A download can take an hour, and a lookup in another terminal has to get the answer cache meanwhile.
func TestADatabaseCommandLeavesTheCacheFree(t *testing.T) {
	isolateConfig(t)
	savedArgs, savedFlags, savedConfig := os.Args, pflag.CommandLine, gConfig
	savedKey, savedBaseURL, savedNoCache := fKey, fBaseURL, fNoCache
	t.Cleanup(func() {
		os.Args, pflag.CommandLine, gConfig = savedArgs, savedFlags, savedConfig
		fKey, fBaseURL, fNoCache = savedKey, savedBaseURL, savedNoCache
	})
	asked := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked = true
		cache, err := OpenCache("key", "", time.Hour)
		if err != nil {
			t.Errorf("the cache is not free while a database command runs: %v", err)
		}
		_ = cache.Close()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer api.Close()

	gConfig = NewConfig()
	pflag.CommandLine = pflag.NewFlagSet("test", pflag.ContinueOnError)
	os.Args = []string{"vpndetection", "db", "url", "x_v1", "--key", "key", "--base-url", api.URL}
	if err := cmdDatabase(); err == nil {
		t.Error("a 404 passed")
	}
	if !asked {
		t.Error("the command asked the API nothing")
	}
}

func holdsOnly(t *testing.T, dir, name string, want []byte) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("the folder holds %v, want %s alone", entries, name)
	}
	if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != string(want) {
		t.Errorf("%s holds %q (%v), want %q", name, got, err, want)
	}
}
