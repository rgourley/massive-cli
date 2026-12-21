package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/zalando/go-keyring"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// KeychainService is the service name of the stored credentials. The Python
// CLI uses the same name and the same account format, so keys it stored still work.
const KeychainService = "massive-cli"

// ConfigDir returns the config folder: MASSIVE_CONFIG_DIR, else ~/.config/massive.
func ConfigDir() string {
	if dir := os.Getenv("MASSIVE_CONFIG_DIR"); dir != "" {
		return expandHome(dir)
	}
	return expandHome("~/.config/massive")
}

// ConfigFile returns the path of config.json.
func ConfigFile() string { return filepath.Join(ConfigDir(), "config.json") }

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	return path
}

// TildePath shows a path under the home folder as ~/...
func TildePath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// ActiveProfile returns the profile from MASSIVE_PROFILE. It returns "" for the default profile.
func ActiveProfile() string {
	name := os.Getenv("MASSIVE_PROFILE")
	if name == "default" {
		return ""
	}
	return name
}

// ProfileName returns the active profile name, with "default" for the default profile.
func ProfileName() string {
	if p := ActiveProfile(); p != "" {
		return p
	}
	return "default"
}

func readConfigFile() *jsonx.Object {
	data, err := os.ReadFile(ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return jsonx.NewObject()
	}
	if err == nil {
		if v, derr := jsonx.DecodeBytes(data); derr == nil {
			if obj, ok := v.(*jsonx.Object); ok {
				return obj
			}
		}
	}
	Warn("could not read %s", ConfigFile())
	return jsonx.NewObject()
}

func writeConfigFile(data *jsonx.Object) error {
	if err := os.MkdirAll(ConfigDir(), 0o700); err != nil {
		return err
	}
	return WriteFileAtomic(ConfigFile(), []byte(jsonx.MustMarshal(data, 0)), 0o600)
}

// WriteFileAtomic writes data to a temporary file in the folder of path and
// then renames it to path. A reader sees the old file or the new file, never a
// part of the new one, and an interrupted write leaves the old file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no effect after the rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ProfileConfig returns the config-file values of the active profile, or an empty object.
func ProfileConfig() *jsonx.Object {
	data, name := readConfigFile(), ActiveProfile()
	if name == "" {
		return data
	}
	profiles, _ := data.Value("profiles").(*jsonx.Object)
	if p, ok := profiles.Value(name).(*jsonx.Object); ok {
		return p
	}
	return jsonx.NewObject()
}

// RequireProfile exits when the active named profile does not exist in the config file
// and holds no keychain credentials.
func RequireProfile() {
	name := ActiveProfile()
	if name == "" {
		return
	}
	profiles, _ := readConfigFile().Value("profiles").(*jsonx.Object)
	if profiles.Has(name) || KeychainSecret("api_key") != "" {
		return
	}
	Dief(ExitUsage, "error: no profile %s. Run `massive --profile %s config set`, or "+
		"`massive config list` to see the profiles.", name, name)
}

// KeychainEnabled reports whether the CLI may use the system keychain.
// MASSIVE_NO_KEYCHAIN=1 turns it off, for example in CI or a container.
func KeychainEnabled() bool {
	return os.Getenv("MASSIVE_NO_KEYCHAIN") == ""
}

// KeychainName returns the name of the system keychain, for messages.
func KeychainName() string {
	switch runtime.GOOS {
	case "darwin":
		return "the macOS Keychain"
	case "windows":
		return "Windows Credential Manager"
	}
	return "the system keyring"
}

func account(profile, field string) string { return profile + ":" + field }

// KeychainSecret returns a credential of the active profile from the keychain, or "".
func KeychainSecret(field string) string {
	if !KeychainEnabled() {
		return ""
	}
	value, err := keyring.Get(KeychainService, account(ProfileName(), field))
	if err != nil {
		if !errors.Is(err, keyring.ErrNotFound) && !errors.Is(err, keyring.ErrUnsupportedPlatform) {
			Warn("could not read %s: %v", KeychainName(), err)
		}
		return ""
	}
	return value
}

// GetSecret returns a credential of the active profile: the keychain first, then the config file.
func GetSecret(field string) string {
	if v := KeychainSecret(field); v != "" {
		return v
	}
	return jsonx.String(ProfileConfig().Value(field))
}

// ResolveKey returns the API key from the --api-key value, MASSIVE_API_KEY, the keychain,
// or the config file.
func ResolveKey(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := os.Getenv("MASSIVE_API_KEY"); v != "" {
		return v
	}
	return GetSecret("api_key")
}

// Field is one credential to store.
type Field struct {
	Name  string
	Value string
}

// SaveSecrets stores credentials of the active profile and returns where they went.
//
// The keychain is used when it is available and useFile is false. Then the
// config file keeps no plain-text copy of these fields.
func SaveSecrets(fields []Field, useFile bool) (string, error) {
	if !useFile && KeychainEnabled() {
		var err error
		for _, f := range fields {
			if err = keyring.Set(KeychainService, account(ProfileName(), f.Name), f.Value); err != nil {
				break
			}
		}
		if err == nil {
			return KeychainName(), removeConfigFields(fields)
		}
		Warn("could not write %s: %v. Using the config file.", KeychainName(), err)
	}
	data := readConfigFile()
	target := profileTarget(data)
	for _, f := range fields {
		target.Set(f.Name, f.Value)
	}
	return ConfigFile(), writeConfigFile(data)
}

// profileTarget returns the object of the active profile inside data. It creates it when absent.
func profileTarget(data *jsonx.Object) *jsonx.Object {
	name := ActiveProfile()
	if name == "" {
		return data
	}
	profiles, ok := data.Value("profiles").(*jsonx.Object)
	if !ok {
		profiles = jsonx.NewObject()
		data.Set("profiles", profiles)
	}
	p, ok := profiles.Value(name).(*jsonx.Object)
	if !ok {
		p = jsonx.NewObject()
		profiles.Set(name, p)
	}
	return p
}

func removeConfigFields(fields []Field) error {
	data := readConfigFile()
	target := data
	if name := ActiveProfile(); name != "" {
		profiles, _ := data.Value("profiles").(*jsonx.Object)
		p, ok := profiles.Value(name).(*jsonx.Object)
		if !ok {
			return nil
		}
		target = p
	}
	changed := false
	for _, f := range fields {
		if target.Has(f.Name) {
			target.Delete(f.Name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return writeConfigFile(data)
}

// ProfileSummary returns the active profile and, for each profile, where its credentials are.
func ProfileSummary() *jsonx.Object {
	data := readConfigFile()
	names := []string{"default"}
	entries := map[string]*jsonx.Object{"default": data}
	if profiles, ok := data.Value("profiles").(*jsonx.Object); ok {
		for _, n := range profiles.Keys() {
			if p, ok := profiles.Value(n).(*jsonx.Object); ok {
				names = append(names, n)
				entries[n] = p
			}
		}
	}
	active := ProfileName()
	if _, ok := entries[active]; !ok {
		names = append(names, active)
		entries[active] = jsonx.NewObject()
	}
	where := func(profile string, values *jsonx.Object, field string) any {
		if KeychainEnabled() {
			if v, err := keyring.Get(KeychainService, account(profile, field)); err == nil && v != "" {
				return "keychain"
			}
		}
		if jsonx.Truthy(values.Value(field)) {
			return "config file"
		}
		return nil
	}
	list := []any{}
	for _, n := range names {
		row := jsonx.NewObject()
		row.Set("name", n)
		row.Set("api_key", where(n, entries[n], "api_key"))
		row.Set("s3_credentials", where(n, entries[n], "s3_secret_access_key"))
		list = append(list, row)
	}
	out := jsonx.NewObject()
	out.Set("active", active)
	out.Set("profiles", list)
	return out
}

// LoadCatalog returns the bundled catalog of WebSocket channels and flat-file datasets.
func LoadCatalog(raw []byte) Catalog {
	var c Catalog
	if err := json.Unmarshal(raw, &c); err != nil {
		panic("the bundled catalog is not valid JSON: " + err.Error())
	}
	return c
}

// Catalog lists the WebSocket channels and flat-file datasets.
type Catalog struct {
	Source   string    `json:"source"`
	Streams  []Stream  `json:"streams"`
	Datasets []Dataset `json:"datasets"`
}

// Column is one field of a stream event or one column of a dataset.
type Column struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// Stream is one WebSocket channel.
type Stream struct {
	Market      string            `json:"market"`
	Name        string            `json:"name"`
	Title       string            `json:"title"`
	Prefix      string            `json:"prefix"`
	Param       string            `json:"param"`
	Feeds       map[string]string `json:"feeds"` // feed name, e.g. real-time -> WebSocket URL
	Description string            `json:"description"`
	Fields      []Column          `json:"fields"`
}

// Dataset is one flat-file dataset.
type Dataset struct {
	Market      string   `json:"market"`
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	DocsPath    string   `json:"docs_path"`
	S3Prefix    string   `json:"s3_prefix"`
	Description string   `json:"description"`
	Columns     []Column `json:"columns"`
}

// FirstLine collapses text to one line of at most limit characters, cut at a word.
func FirstLine(text string, limit int) string {
	t := strings.Join(strings.Fields(text), " ")
	if len([]rune(t)) <= limit {
		return t
	}
	cut := string([]rune(t)[:limit])
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + "…"
}
