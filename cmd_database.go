package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/pflag"
	"github.com/vpndetection-io/cli/v2/lib"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

func printHelpDatabase() {
	fmt.Printf(
		`Usage: %[1]s database <cmd> [<opts>] [<args>]
       %[1]s db <cmd> [<opts>] [<args>]

Description:
  The licensed datasets: the same classifications the API answers per address,
  published as files you host yourself.

  Access is granted by contract rather than bought self-serve, and needs a key
  carrying the 'db.download' scope. '%[1]s database list' shows every
  published dataset and where your organization's license for it stands.

Commands:
  list                 published datasets, with your license beside each.
  metadata <id>        what is inside one: columns, row count, sizes, build date.
  checksum <id>        digests of one published file.
  download <id> [out]  fetch it, verifying the checksum.
  url <id>             print a time-limited download URL, for curl or wget.
  downloads            your organization's recent download attempts.

Examples:
  $ %[1]s db list
  $ %[1]s db metadata vpn_ip_v1
  $ %[1]s db download vpn_ip_v1
  $ %[1]s db download cdn_ip_v1 --format mmdb cdn.mmdb
  $ curl -fL "$(%[1]s db url vpn_ip_v1)" -o vpn_ip_v1.csv.gz

Options:
  --format <csvgz | mmdb>
    which published file. Default: csvgz. The provider catalogs are keyed by
    provider rather than by address, so they have no mmdb.
  --limit <n>
    how many download records to show. Default: 50.
  --stdout
    write a download to standard output instead of a file, unverified.
  --no-verify
    put the file in place without checking its checksum.
  --retries <n>
    retries per request.
  --json, -j
    output JSON instead of a table.
  --help, -h
    show help.
`, progBase)
}

func cmdDatabase() error {
	var (
		fFormat   string
		fJSON     bool
		fLimit    int
		fStdout   bool
		fNoVerify bool
	)
	globalFlags()
	lookupFlags()
	pflag.StringVar(&fFormat, "format", string(vpndetection.FormatCSVGZ), "which published file.")
	pflag.BoolVarP(&fJSON, "json", "j", false, "output JSON.")
	pflag.IntVar(&fLimit, "limit", 0, "how many download records to show.")
	pflag.BoolVar(&fStdout, "stdout", false, "write the download to standard output.")
	pflag.BoolVar(&fNoVerify, "no-verify", false, "skip the checksum check after downloading.")
	args := parseSubFlags()

	if fHelp || len(args) == 0 {
		printHelpDatabase()
		return nil
	}

	// No database call is cached, and the cache has one lock: a long download
	// would hold it, and every lookup meanwhile would wait for it.
	fNoCache = true
	client, err := NewClient()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.requireKey("a database command"); err != nil {
		return err
	}

	// No timeout on the parent: a download is bounded by its own transfer, not
	// by a deadline that would kill a multi-gigabyte fetch part way through.
	ctx := context.Background()
	db := client.Database()

	switch strings.ToLower(args[0]) {
	case "list", "ls":
		return dbList(ctx, db, fJSON)
	case "metadata", "meta":
		if len(args) != 2 {
			return errors.New("usage: database metadata <id>")
		}
		return dbMetadata(ctx, db, args[1])
	case "checksum", "checksums":
		if len(args) != 2 {
			return errors.New("usage: database checksum <id>")
		}
		return dbChecksum(ctx, db, args[1], fFormat, fJSON)
	case "url":
		if len(args) != 2 {
			return errors.New("usage: database url <id>")
		}
		return dbURL(ctx, db, args[1], fFormat)
	case "download", "dl":
		if len(args) < 2 || len(args) > 3 {
			return errors.New("usage: database download <id> [<output>]")
		}
		out := ""
		if len(args) == 3 {
			out = args[2]
		}
		return dbDownload(ctx, db, args[1], fFormat, out, fStdout, fNoVerify)
	case "downloads", "history":
		return dbDownloads(ctx, db, fLimit, fJSON)
	default:
		printHelpDatabase()
		return fmt.Errorf("%q is not a database subcommand", args[0])
	}
}

func dbList(ctx context.Context, db *vpndetection.DatabaseAPI, asJSON bool) error {
	items, err := db.List(ctx)
	if err != nil {
		return explainDatabase(err)
	}
	if asJSON {
		return emitJSON(items)
	}
	if len(items) == 0 {
		fmt.Println("no datasets licensed to this organization")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tLICENSE\tSTANDING\tTERM")
	now := time.Now()
	for _, d := range items {
		for _, v := range d.Versions {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				v.ID, d.Name, licenseType(d), d.Standing, licenseTerm(d, now))
		}
	}
	return w.Flush()
}

// licenseType renders what the license permits, or nothing at all.
//
// Nil since v4: the catalog lists every published database, not just the
// ones an organization holds, so an unlicensed row genuinely has no type. The
// `standing` column already says `unlicensed`, so an empty cell here reads
// correctly rather than needing a word of its own.
func licenseType(d vpndetection.Database) string {
	if d.LicenseType == nil {
		return ""
	}
	return string(*d.LicenseType)
}

// licenseTerm renders when a license ends, or when it starts if it has not yet,
// which is what a holder has to act on. An empty string means there is nothing
// to act on.
func licenseTerm(d vpndetection.Database, now time.Time) string {
	switch {
	// Never bought is not the same as lapsed, and since v4 the catalog lists
	// both. `standing` already carries the distinction; saying "lapsed" against
	// a database nobody ever held would invent a history.
	case d.Standing == vpndetection.StandingUnlicensed:
		return ""
	// The API reads a license whose term has not begun as `expired` until it
	// starts, so without this a contract just signed would read "lapsed".
	case d.Starts != nil && now.Before(*d.Starts):
		return "starts " + d.Starts.Format("2006-01-02")
	case !d.InTerm:
		return "lapsed"
	case d.Expires != nil:
		return "until " + d.Expires.Format("2006-01-02")
	case d.RenewsAt != nil:
		return "renews " + d.RenewsAt.Format("2006-01-02")
	default:
		return ""
	}
}

func dbMetadata(ctx context.Context, db *vpndetection.DatabaseAPI, id string) error {
	meta, err := db.Metadata(ctx, id)
	if err != nil {
		return explainDatabase(err)
	}
	return emitJSON(meta)
}

func dbChecksum(ctx context.Context, db *vpndetection.DatabaseAPI, id, format string, asJSON bool) error {
	sums, err := db.Checksums(ctx, id, vpndetection.Format(format))
	if err != nil {
		return explainDatabase(err)
	}
	if asJSON {
		return emitJSON(sums)
	}
	for _, pair := range [][2]string{
		{"md5", sums.MD5}, {"sha1", sums.SHA1},
		{"sha256", sums.SHA256}, {"sha512", sums.SHA512},
	} {
		// A digest the exporter did not write is an empty string, and printing
		// an empty row would read as a digest of nothing.
		if pair[1] != "" {
			fmt.Printf("%-7s %s\n", pair[0], pair[1])
		}
	}
	return nil
}

func dbURL(ctx context.Context, db *vpndetection.DatabaseAPI, id, format string) error {
	url, err := db.DownloadURL(ctx, id, vpndetection.Format(format))
	if err != nil {
		return explainDatabase(err)
	}
	fmt.Println(url)
	return nil
}

func dbDownloads(ctx context.Context, db *vpndetection.DatabaseAPI, limit int, asJSON bool) error {
	items, err := db.Downloads(ctx, limit)
	if err != nil {
		return explainDatabase(err)
	}
	if asJSON {
		return emitJSON(items)
	}
	if len(items) == 0 {
		fmt.Println("no downloads recorded")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tDATASET\tFORMAT\tOUTCOME\tSIZE")
	for _, d := range items {
		size := ""
		if d.Bytes != nil {
			size = humanBytes(int64(*d.Bytes))
		}
		name := d.DatasetID
		if d.Sample {
			name += " (sample)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			d.Created.Format(time.RFC3339), name, d.Format, d.Outcome, size)
	}
	return w.Flush()
}

// The database calls a download makes, which *vpndetection.DatabaseAPI answers and a test can stand in for.
type databaseFiles interface {
	Download(ctx context.Context, id string, format vpndetection.Format, dst io.Writer) (int64, error)
	Checksums(ctx context.Context, id string, format vpndetection.Format) (*vpndetection.Checksums, error)
}

func dbDownload(
	ctx context.Context, db databaseFiles,
	id, format, out string, toStdout, noVerify bool,
) error {
	f := vpndetection.Format(format)

	if toStdout {
		// Nothing to verify against: the bytes are gone as they arrive, and
		// buffering a multi-gigabyte file to hash it would defeat the point.
		n, err := db.Download(ctx, id, f, os.Stdout)
		if err != nil {
			return explainDatabase(err)
		}
		fmt.Fprintf(os.Stderr, "%s written\n", humanBytes(n))
		return nil
	}

	if out == "" {
		out = id + "." + extensionFor(f)
	}

	// The checksum before the download, not after: a download is of the build live when it starts, so a
	// checksum taken after a long transfer could name a build published meanwhile and call a good file bad.
	var sums *vpndetection.Checksums
	var sumsErr error
	if !noVerify {
		sums, sumsErr = db.Checksums(ctx, id, f)
	}

	file, err := openPart(out)
	if err != nil {
		return err
	}
	defer file.Close()

	fmt.Fprintf(os.Stderr, "downloading %s (%s) to %s...\n", id, format, out)
	n, err := fetchInto(ctx, db, id, f, file)
	if err != nil {
		return explainDatabase(err)
	}
	verified := sums != nil && sums.SHA256 != ""
	if verified {
		if err := check(ctx, db, id, f, out, file, sums.SHA256); err != nil {
			return err
		}
	}
	// Still locked: once it is not, another run could write into it before it is moved.
	if err := rename(file.Name(), out); err != nil {
		return fmt.Errorf("the download is complete, but could not be moved into place: %w\n%s",
			err, keptNotice(file, out))
	}
	fmt.Fprintf(os.Stderr, "%s written\n", humanBytes(n))

	switch {
	case verified:
		fmt.Fprintln(os.Stderr, "sha256 verified")
	case noVerify:
	case sumsErr != nil:
		// The file is on disk and intact as far as we know; failing the command
		// over an unavailable checksum would throw away a good download.
		fmt.Fprintf(os.Stderr, "warn: could not fetch checksums to verify: %v\n", explainDatabase(sumsErr))
	default:
		fmt.Fprintln(os.Stderr, "warn: no sha256 published for this file; not verified")
	}
	return nil
}

// errPartVanished signals that an existing .part disappeared between the
// exclusive create attempt and opening it, so openPart retries.
var errPartVanished = errors.New("part vanished")

// openPart opens the file a download to out arrives in, and locks it, so that a
// second run downloading to the same out is refused rather than writing over
// this one's bytes between their check and their move. It is beside out, where a
// rename is atomic, under one fixed name, so a run killed part way leaves a file
// the next run overwrites rather than one more each time, and its lock goes
// with it.
func openPart(out string) (*os.File, error) {
	path := out + ".part"
	for range 100 {
		// One left in a shared folder would have the download write to, or create, what it names.
		if named, err := os.Lstat(path); err == nil && named.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a link; remove it, or name another file", path)
		}
		file, created, err := openShared(path)
		if errors.Is(err, errPartVanished) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !created {
			if err := checkPartFile(file, path); err != nil {
				_ = file.Close()
				return nil, err
			}
		}
		locked, err := tryLock(file)
		if err == nil && !locked {
			_ = file.Close()
			return nil, fmt.Errorf("another download to %s is still running; wait for it, or name another file", out)
		}
		// An error is a file system that has no locks, as some network ones,
		// where a download works as it would alone.
		if !created {
			if err := ownPart(file, path); err != nil {
				_ = file.Close()
				return nil, err
			}
		}
		if stillAt(file, path) {
			return file, nil
		}
		// The run that held it moved or removed it between the open and the lock.
		_ = file.Close()
	}
	return nil, fmt.Errorf("other downloads to %s keep starting; wait for them, or name another file", out)
}

// stillAt reports whether path names file itself, which a link to it does not.
func stillAt(file *os.File, path string) bool {
	opened, err := file.Stat()
	if err != nil {
		return false
	}
	named, err := os.Lstat(path)
	return err == nil && os.SameFile(opened, named)
}

// fetchInto downloads into file and returns the size. A download that fails
// leaves nothing.
func fetchInto(
	ctx context.Context, db databaseFiles, id string, f vpndetection.Format, file *os.File,
) (int64, error) {
	// What a killed run left.
	err := file.Truncate(0)
	var n int64
	if err == nil {
		n, err = db.Download(ctx, id, f, file)
	}
	if err == nil {
		// A disk that filled up can say so only here. A file system that cannot
		// be asked, as some shared folders, says nothing of the file.
		err = file.Sync()
		if syncUnsupported(err) {
			err = nil
		}
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return n, err
}

// check refuses a file whose digest is not want, taken before its download.
func check(
	ctx context.Context, db databaseFiles,
	id string, f vpndetection.Format, out string, file *os.File, want string,
) error {
	got, err := sha256Of(file)
	if err != nil || got == want {
		return err
	}
	// A build published between the checksum and the download's start: the checksum now names it.
	again, err := db.Checksums(ctx, id, f)
	switch {
	case err != nil:
		return fmt.Errorf(
			"the download does not match the checksum taken before it, and asking for the checksum again failed: "+
				"%w\n%s", explainDatabase(err), keptUnchecked(file, out))
	case again.SHA256 == "":
		return fmt.Errorf(
			"the download does not match the checksum taken before it, and none is published for it now\n%s",
			keptUnchecked(file, out))
	case again.SHA256 != got:
		_ = os.Remove(file.Name())
		return fmt.Errorf(
			"checksum mismatch: got %s, expected %s\nthe download was deleted, and nothing was written to %s",
			got, want, out)
	}
	return nil
}

// keptNotice moves a whole download that could not go into place off the .part
// name and says where it is.
func keptNotice(file *os.File, out string) string {
	path, safe := keep(file, out)
	if !safe {
		return fmt.Sprintf("it is still at %s (the next download to %s will overwrite it)", path, out)
	}
	return fmt.Sprintf("it is at %s", path)
}

// keptUnchecked keeps a download that is not known to be bad, and says so.
func keptUnchecked(file *os.File, out string) string {
	path, safe := keep(file, out)
	if !safe {
		return fmt.Sprintf(
			"it is still unchecked at %s (the next download to %s will overwrite it), and nothing was written to %s",
			path, out, out)
	}
	return fmt.Sprintf("it is kept unchecked at %s, and nothing was written to %s", path, out)
}

// keep moves a whole download that could not go into place, which can be a
// multi-gigabyte file, to a name no later run writes to before it has another
// to put there. It returns where the file is and whether that name is safe from
// the next run's truncate.
func keep(file *os.File, out string) (string, bool) {
	kept := out + ".unchecked"
	if err := rename(file.Name(), kept); err == nil {
		return kept, true
	}
	for i := 1; i <= 100; i++ {
		cand := fmt.Sprintf("%s.unchecked.%d", out, i)
		if _, err := os.Lstat(cand); !os.IsNotExist(err) {
			continue
		}
		// One try: a directory that refuses renames would otherwise stall two seconds per name on Windows.
		if err := os.Rename(file.Name(), cand); err == nil {
			return cand, true
		}
		break
	}
	return file.Name(), false
}

// extensionFor names the file a format produces.
func extensionFor(f vpndetection.Format) string {
	if f == vpndetection.FormatMMDB {
		return "mmdb"
	}
	return "csv.gz"
}

// sha256Of digests a file from its start, without holding it in memory.
func sha256Of(file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// emitJSON prints a value indented, which is how this API's own responses are
// served and how a person reads one in a terminal.
func emitJSON(v any) error {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Printf("%s\n", lib.PrintableJSON(body))
	return err
}
