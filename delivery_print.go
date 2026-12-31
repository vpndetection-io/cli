package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/vpndetection-io/cli/v2/lib"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

// printDestination prints a destination, what to set up on the customer's side
// for it, and the command that comes next.
func printDestination(r *vpndetection.DeliveryDestinationResult) {
	x := r.Destination
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	line := func(name, value string) {
		if value != "" {
			fmt.Fprintf(w, "%s\t%s\n", name, lib.Printable(value))
		}
	}
	line("id", x.ID)
	line("name", x.Name)
	line("kind", x.Kind)
	line("to", x.Target)
	line("state", stateOf(x))
	line("databases", deliveredFiles(x.Files))
	if mode := deref(x.Mode); mode != "" {
		if x.RetentionDays != nil {
			mode += ", builds kept " + plural(*x.RetentionDays, "day")
		}
		line("mode", mode)
	}
	line("tested", at(x.Verified))
	line("delivered", at(x.LastSuccess))
	line("failing", at(x.FailingSince))
	line("last error", deref(x.LastError))
	line("host key", strings.Join(x.HostKeyFingerprints, ", "))
	line("signing key", deref(r.SigningSecret))
	_ = w.Flush()

	// Once it delivers without error, the customer's side is set up.
	if x.State == "draft" || x.FailingSince != nil {
		if setup := setupText(r); setup != "" {
			fmt.Printf("\n%s", setup)
		}
	}
	if next := nextCommand(x); next != "" {
		fmt.Printf("\nNext:\n  $ %s delivery %s\n", progBase, next)
	}
}

// setupText formats the commands that set the customer's side up, each policy
// in full beside the command that writes it into a file.
func setupText(r *vpndetection.DeliveryDestinationResult) string {
	x := r.Destination
	text := func(name string) string {
		value, _ := r.Setup[name].(string)
		return lib.Printable(value)
	}
	config := func(name string) string {
		value, _ := x.Config[name].(string)
		return lib.Printable(value)
	}
	item := func(name string) string {
		return fmt.Sprintf("%s delivery setup %s %s", progBase, x.ID, name)
	}
	policy := func(name string) string {
		out, _ := json.MarshalIndent(r.Setup[name], "", "  ")
		return string(lib.PrintableJSON(out))
	}
	switch x.Kind {
	case "webhook":
		again := "the signing key"
		if r.SigningSecret != nil {
			again = "it again"
		}
		return fmt.Sprintf("On your side: verify each event with the signing key, by the Standard Webhooks spec: "+
			"https://docs.vpndetection.io/integrations/webhooks\n`%s delivery secret %s` prints %s.\n",
			progBase, x.ID, again)
	case "s3":
		if r.Setup["trust_policy"] == nil || r.Setup["permissions_policy"] == nil {
			return ""
		}
		_, role, _ := strings.Cut(config("roleArn"), ":role/")
		// A role in a folder is created there, or its ARN is another one.
		folder := ""
		if i := strings.LastIndex(role, "/"); i >= 0 {
			folder, role = " --path /"+role[:i+1], role[i+1:]
		}
		return fmt.Sprintf(`On your side: a role we can take on, which may write to the bucket.
  $ %[1]s > trust-policy.json
  $ %[2]s > permissions-policy.json
  $ aws iam create-role --role-name %[3]s%[6]s --assume-role-policy-document file://trust-policy.json
  $ aws iam put-role-policy --role-name %[3]s --policy-name vpndetection-delivery --policy-document file://permissions-policy.json
If the role is there already, in place of create-role, though it replaces the
role's whole trust policy: put what that one lists into the file first.
  $ aws iam update-assume-role-policy --role-name %[3]s --policy-document file://trust-policy.json

trust-policy.json:
%[4]s

permissions-policy.json:
%[5]s
`, item("trust_policy"), item("permissions_policy"), role, policy("trust_policy"), policy("permissions_policy"), folder)
	case "s3_compatible":
		if r.Setup["permissions_policy"] == nil {
			return ""
		}
		return fmt.Sprintf("On your side: the access key may write there. On AWS, this policy allows it:\n%s\n",
			policy("permissions_policy"))
	case "gcs":
		file, _ := r.Setup["verification_file"].(map[string]any)
		path, _ := file["path"].(string)
		if path == "" {
			return ""
		}
		return fmt.Sprintf(`On your side: let our service account write to the bucket, and put a file there
that shows the bucket is yours.
  $ gcloud storage buckets add-iam-policy-binding gs://%s --member=serviceAccount:%s --role=%s
  $ %s | gcloud storage cp - %s
`, config("bucket"), text("service_account"), text("role"), item("verification_file"), lib.Printable(path))
	case "azure_blob":
		if perms := text("sas_permissions"); perms != "" {
			return fmt.Sprintf("On your side: give the container SAS URL permissions %s.\n", perms)
		}
	case "sftp":
		if text("public_key") == "" {
			return ""
		}
		return fmt.Sprintf("On your side: add our public key to %s's ~/.ssh/authorized_keys on the server.\n%s\n",
			config("username"), text("public_key"))
	}
	return ""
}

// hasPendingSetup reports whether setup has fields that are not filled in yet.
func hasPendingSetup(r *vpndetection.DeliveryDestinationResult) bool {
	if r.Destination.Kind == "sftp" && r.Destination.Config["auth"] == password {
		return false
	}
	return len(r.Setup) > 0
}

// nextCommand is the subcommand a draft's next step takes, or a paused
// destination's, or where to see the first file of one just activated.
func nextCommand(x vpndetection.DeliveryDestination) string {
	switch deref(x.Next) {
	case "configure":
		return fmt.Sprintf("update %s <field>=<value>...", x.ID)
	case "choose_files":
		return fmt.Sprintf("update %s --database <id>", x.ID)
	case "test", "activate":
		return fmt.Sprintf("%s %s", *x.Next, x.ID)
	}
	switch {
	case x.State == "paused" && deref(x.PausedReason) != "admin":
		return "resume " + x.ID
	case x.State == "active" && x.LastSuccess == nil:
		return "history " + x.ID
	}
	return ""
}

func printTest(r *vpndetection.DeliveryTestResult, id, next string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, s := range r.Steps {
		outcome := "ok"
		switch {
		case s.OK:
		case s.Warning != nil && *s.Warning:
			outcome = "warning"
		default:
			outcome = "failed"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", outcome, s.Step,
			strings.TrimSpace(deref(s.Code)+" "+lib.Printable(deref(s.Detail))))
	}
	_ = w.Flush()
	if r.Fingerprints != nil && len(*r.Fingerprints) > 0 {
		fmt.Printf("host key %s\n", lib.Printable(strings.Join(*r.Fingerprints, ", ")))
	}
	if r.OK {
		if next != "" {
			fmt.Printf("\npassed. Next:\n  $ %s delivery %s\n", progBase, next)
		} else {
			fmt.Println("\npassed.")
		}
		return
	}
	if len(r.Steps) == 1 && r.Steps[0].Step == "webhook" {
		fmt.Println("\nYour endpoint has to answer the event with a 2xx.")
		return
	}
	fmt.Printf("\n`%s delivery setup %s` shows what to set up on your side.\n"+
		"A role or a grant made just now can take a minute to count: test again.\n", progBase, id)
}

func stateOf(x vpndetection.DeliveryDestination) string {
	switch reason := deref(x.PausedReason); {
	case x.State == "paused" && reason == "failing":
		return "paused, after three days of failures"
	case x.State == "paused" && reason == "admin":
		return "paused by VPNDetection"
	}
	return x.State
}

func deliveredFiles(files []vpndetection.DeliveryFile) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = fileName(f.DatasetID, f.Format)
	}
	return listed(names)
}

func filesOf(files []vpndetection.DeliveryFileChoice) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = fileName(f.DatasetID, f.Format)
	}
	return listed(names)
}

// fileName is a selected file as --database takes it. A webhook's are of every
// format, which the API writes as *.
func fileName(dataset, format string) string {
	if format == "*" {
		return dataset
	}
	return dataset + ":" + format
}

func listed(names []string) string {
	if len(names) == 0 {
		return "no database yet"
	}
	return strings.Join(names, ", ")
}

// changesOf is what an update changes, a credential by its name alone.
func changesOf(fields []string, r vpndetection.DeliveryUpdateRequest, o deliveryOpts) []string {
	changes := append([]string{}, fields...)
	add := func(given bool, change string) {
		if given {
			changes = append(changes, change)
		}
	}
	hasField := func(want string) bool {
		for _, f := range fields {
			name, _, _ := strings.Cut(f, "=")
			if squashed(name) == want {
				return true
			}
		}
		return false
	}
	add(r.Secret != nil && r.Config["auth"] == password && !hasField("auth"), "auth=password")
	add(r.Name != "", "name="+r.Name)
	add(r.Files != nil, "databases "+filesOf(r.Files))
	add(r.Mode != "", "mode "+r.Mode)
	add(o.retention == "all", "every build kept")
	add(o.retention != "" && o.retention != "all", "builds kept for this many days: "+o.retention)
	cred := "a new credential"
	if o.secretFile == "" && os.Getenv("VPNDETECTION_DELIVERY_SECRET") != "" {
		cred = "a new credential from VPNDETECTION_DELIVERY_SECRET"
	}
	add(r.SASURL != "" || r.Secret != nil, cred)
	add(r.ResetHostKey, "the server's key forgotten")
	return changes
}

func at(when *time.Time) string {
	if when == nil {
		return ""
	}
	return when.Format(time.RFC3339)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func shortened(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
