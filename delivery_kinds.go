package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"golang.org/x/term"
)

// A deliveryKind is one kind of destination: the fields its config takes, and
// the credential it holds, if any.
//
// The API drops a config field it does not know without a word, so a misspelled
// optional one, a prefix say, would deliver to the wrong folder. Refused here by
// name instead.
type deliveryKind struct {
	id       string
	title    string
	required []string
	fields   map[string]fieldType
	// The credential's name, for a kind that always holds one.
	secret string
}

type fieldType int

const (
	textField fieldType = iota
	numberField
	boolField
	// credentialField goes with the credential, not in the config: half of a
	// pair, and no secret alone.
	credentialField
)

const (
	secretAccessKey = "secretAccessKey"
	accessKeyID     = "accessKeyId"
	sasURL          = "sas_url"
	password        = "password"
)

var deliveryKinds = []deliveryKind{
	{id: "webhook", title: "Webhook", required: []string{"url"}, fields: map[string]fieldType{"url": textField}},
	{id: "s3", title: "Amazon S3", required: []string{"bucket", "region", "roleArn"}, fields: map[string]fieldType{
		"bucket": textField, "region": textField, "roleArn": textField, "prefix": textField,
	}},
	{id: "s3_compatible", title: "S3-compatible storage", required: []string{"endpoint", "bucket"},
		secret: secretAccessKey, fields: map[string]fieldType{
			"endpoint": textField, "bucket": textField, "region": textField, "prefix": textField,
			"pathStyle": boolField, accessKeyID: credentialField,
		}},
	{id: "gcs", title: "Google Cloud Storage", required: []string{"bucket"}, fields: map[string]fieldType{
		"bucket": textField, "prefix": textField,
	}},
	{id: "azure_blob", title: "Azure Blob Storage", secret: sasURL, fields: map[string]fieldType{
		"prefix": textField,
	}},
	{id: "sftp", title: "SFTP server", required: []string{"host", "username"}, fields: map[string]fieldType{
		"host": textField, "port": numberField, "username": textField, "path": textField, "auth": textField,
	}},
	{id: "ftps", title: "FTPS server", required: []string{"host", "username"}, secret: password,
		fields: map[string]fieldType{
			"host": textField, "port": numberField, "username": textField, "path": textField,
			"tls": textField, "skipCertVerify": boolField,
		}},
}

func kindIDs() []string {
	ids := make([]string, len(deliveryKinds))
	for i, k := range deliveryKinds {
		ids[i] = k.id
	}
	return ids
}

// parseKind reads a kind as the API spells it, or with dashes or in capitals.
func parseKind(name string) (deliveryKind, error) {
	for _, k := range deliveryKinds {
		if squashed(k.id) == squashed(name) || (k.id == "azure_blob" && squashed(name) == "azure") {
			return k, nil
		}
	}
	return deliveryKind{}, fmt.Errorf("%q is no kind of destination; one of %s", name, strings.Join(kindIDs(), ", "))
}

// squashed is a name without what people spell differently: roleArn, role_arn
// and role-arn are one.
func squashed(name string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(name))
}

// parse reads <field>=<value> arguments into a config, and the parts of a
// credential that are typed.
func (k deliveryKind) parse(args []string) (config map[string]any, credential map[string]string, err error) {
	config = map[string]any{}
	for _, arg := range args {
		name, value, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, nil, fmt.Errorf("expected <field>=<value>, got %q", arg)
		}
		if slices.Contains([]string{"secretaccesskey", "sasurl", "password", "privatekey"}, squashed(name)) {
			// The value stays out of the message: this one goes to logs.
			return nil, nil, fmt.Errorf(
				"%s is a credential, which a shell keeps in its history; pass --secret-file <path>, "+
					"or set VPNDETECTION_DELIVERY_SECRET", name)
		}
		field, kind, ok := k.field(name)
		if !ok {
			return nil, nil, fmt.Errorf("%s has no field %q; it takes %s", k.id, name, strings.Join(k.fieldNames(), ", "))
		}
		switch kind {
		case credentialField:
			credential = map[string]string{field: value}
		case numberField:
			n, err := strconv.Atoi(value)
			if err != nil {
				return nil, nil, fmt.Errorf("%s is a number, not %q", field, value)
			}
			config[field] = n
		case boolField:
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, nil, fmt.Errorf("%s is true or false, not %q", field, value)
			}
			config[field] = b
		default:
			config[field] = value
		}
	}
	return config, credential, nil
}

func (k deliveryKind) field(name string) (string, fieldType, bool) {
	for field, kind := range k.fields {
		if squashed(field) == squashed(name) {
			return field, kind, true
		}
	}
	return "", 0, false
}

func (k deliveryKind) fieldNames() []string {
	names := make([]string, 0, len(k.fields))
	for name := range k.fields {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// missing is the fields a destination of this kind cannot be tested without.
func (k deliveryKind) missing(config map[string]any) []string {
	var missing []string
	for _, name := range k.required {
		if config[name] == nil || config[name] == "" {
			missing = append(missing, name)
		}
	}
	return missing
}

// takeSecret puts the credential into the request: from --secret-file, or for a
// new destination that needs one from VPNDETECTION_DELIVERY_SECRET or typed at
// the terminal unseen.
func (k deliveryKind) takeSecret(r *vpndetection.DeliveryUpdateRequest, o deliveryOpts, adding bool) error {
	name := k.secret
	if k.id == "sftp" {
		auth, chosen := r.Config["auth"].(string)
		if chosen && auth != "key" && auth != password {
			return fmt.Errorf("auth is key or password, not %q", auth)
		}
		if chosen && auth == "key" && o.secretFile != "" {
			return errors.New("auth=key takes no password; the public key to allow comes with the answer")
		}
		if auth == "key" || (adding && !chosen && o.secretFile == "" && os.Getenv("VPNDETECTION_DELIVERY_SECRET") == "") {
			// Without a password the API makes a key pair, whose public half the server takes.
			if adding {
				r.Config["auth"] = "key"
			}
			return nil
		}
		name = password
	}
	if name == "" {
		if o.secretFile != "" {
			return fmt.Errorf("a %s destination takes no credential", k.id)
		}
		return nil
	}
	value, err := readSecret(name, o.secretFile, adding)
	if err != nil {
		return err
	}
	if value == "" {
		if r.Secret != nil {
			return fmt.Errorf("%s goes with its %s: pass --secret-file too", accessKeyID, name)
		}
		return nil
	}
	switch name {
	case sasURL:
		r.SASURL = value
	case secretAccessKey:
		if r.Secret[accessKeyID] == "" {
			return fmt.Errorf("the %s goes with its %s=<id>", name, accessKeyID)
		}
		r.Secret[secretAccessKey] = value
	default:
		if k.id == "sftp" {
			r.Config["auth"] = password
		}
		r.Secret = map[string]string{password: value}
	}
	return nil
}

func readSecret(name, file string, adding bool) (string, error) {
	var value string
	switch {
	case file == "-":
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", err
		}
		value = string(raw)
	case file != "":
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		value = string(raw)
	case !adding:
		// Not the variable, which a shell that added this destination still
		// holds: a new credential returns it to a draft.
		return "", nil
	case os.Getenv("VPNDETECTION_DELIVERY_SECRET") != "":
		value = os.Getenv("VPNDETECTION_DELIVERY_SECRET")
	case term.IsTerminal(int(os.Stdin.Fd())):
		fmt.Fprintf(os.Stderr, "%s: ", name)
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		value = string(raw)
	}
	// An editor ends a file with a line break, which is no part of a credential.
	value = strings.TrimRight(value, "\r\n")
	if value == "" {
		return "", fmt.Errorf("this destination needs its %s: pass --secret-file <path>, or set "+
			"VPNDETECTION_DELIVERY_SECRET", name)
	}
	return value, nil
}
