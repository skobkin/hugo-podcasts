package build

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

// The catalog and the texts of the feeds are custom output formats of the home
// page. Each is enabled only through the environment of one Hugo run, so sites
// need no configuration for them and never publish them. That run also gives its
// files a random name, which keeps them apart from any file of the site.
const (
	catalogFormat = "podcastcatalog"
	textsFormat   = "podcasttexts"
	staticFormat  = "podcaststatic" // matches no output, so only static files remain
	segments      = `{"podcastcatalog":{"includes":[{"kind":"home","output":"podcastcatalog"}]},"podcasttexts":{"includes":[{"kind":"home","output":"podcasttexts"}]},"podcaststatic":{"includes":[{"output":"podcaststatic"}]}}`
)

func (o *Options) command(extraEnv []string, args ...string) (*exec.Cmd, error) {
	hugo, err := exec.LookPath(o.Hugo)
	if err != nil {
		return nil, fmt.Errorf("cannot find Hugo: %w", err)
	}
	if hugo, err = filepath.Abs(hugo); err != nil {
		return nil, err
	}
	if o.BaseURL != "" {
		args = append(args, "--baseURL", o.BaseURL)
	}
	if o.Environment != "" {
		args = append(args, "--environment", o.Environment)
	}
	cmd := exec.Command(hugo, args...)
	cmd.Dir = o.Site
	cmd.Env = append(os.Environ(),
		"HUGO_MODULE_PROXY=off", // modules are downloaded during setup, never during a build
		"HUGO_PARAMS_PODCASTS_PROFILE="+o.Profile(),
	)
	if o.dataDir != "" {
		cmd.Env = append(cmd.Env, "HUGO_PARAMS_PODCASTS_DATADIR="+o.dataDir)
	}
	cmd.Env = append(cmd.Env, extraEnv...)
	return cmd, nil
}

// buildFlags are shared by the runs that must see the same content. Drafts,
// scheduled and expired pages are controlled by the profile alone.
//
// The destination is always a new directory, so there is nothing to clean. The
// flag is set because Hugo then copies all static files before it renders,
// instead of doing both at once. A file written by both therefore always ends up
// with the rendered contents, which checkStatic can detect.
func (o *Options) buildFlags(destination string) ([]string, error) {
	destination, err := filepath.Abs(destination)
	if err != nil {
		return nil, err
	}
	include := strconv.FormatBool(o.Preview)
	return []string{
		"--destination", destination,
		"--clock", o.Clock,
		"--cleanDestinationDir",
		"--buildDrafts=" + include, "--buildFuture=" + include, "--buildExpired=" + include,
	}, nil
}

type siteConfig struct {
	BaseURL        string                    `json:"baseurl"`
	DisableAliases bool                      `json:"disablealiases"`
	CanonifyURLs   bool                      `json:"canonifyurls"`
	RelativeURLs   bool                      `json:"relativeurls"`
	Outputs        map[string][]string       `json:"outputs"`
	OutputFormats  map[string]map[string]any `json:"outputformats"`
}

func (o *Options) siteConfig() (*siteConfig, error) {
	cmd, err := o.command(nil, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if bytes.Contains(stderr.Bytes(), []byte("module lookup disabled")) {
			return nil, errors.New("a Go module that the site needs is not in Hugo's module cache; run \"hugo config\" in the site directory once with network access")
		}
		return nil, fmt.Errorf("hugo cannot read the site configuration: %w\n%s%s", err, &stderr, &stdout)
	}
	var c siteConfig
	if err := json.Unmarshal(stdout.Bytes(), &c); err != nil {
		return nil, fmt.Errorf("unexpected output of hugo config: %w", err)
	}
	return &c, nil
}

// readCatalog lets Hugo write its parsed content as one JSON file. Only static
// files are left in the destination.
func (o *Options) readCatalog(config *siteConfig, destination string) (*content.Source, error) {
	name, err := o.renderFormat(config, catalogFormat, "read the content", destination)
	if err != nil {
		return nil, err
	}
	var source *content.Source
	err = takeFiles(destination, name, func(b []byte) error {
		var s content.Source
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("unexpected content catalog from hugo: %w", err)
		}
		if s.Pages != nil {
			source = &s
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, errors.New("hugo wrote no content catalog; check that the home page is not disabled, and that neither its front matter nor a language sets its own outputs for it")
	}
	if config.DisableAliases {
		for i := range source.Pages {
			source.Pages[i].Aliases = nil // Hugo writes no redirects
		}
	}
	return source, nil
}

// renderFormat lets Hugo render only one of the module's formats of the home
// page. It returns the name of the files, which Hugo writes for every language.
func (o *Options) renderFormat(config *siteConfig, formatName, purpose, destination string) (string, error) {
	outputs := maps.Clone(config.Outputs)
	if outputs == nil {
		outputs = map[string][]string{}
	}
	if !slices.Contains(outputs["home"], formatName) {
		outputs["home"] = append(slices.Clone(outputs["home"]), formatName)
	}
	outputsJSON, err := json.Marshal(outputs)
	if err != nil {
		return "", err
	}
	flags, err := o.buildFlags(destination)
	if err != nil {
		return "", err
	}
	name := formatName + "-" + strings.ToLower(rand.Text())
	// An environment variable replaces the whole definition of the format, so
	// every field of the module's definition is repeated.
	var format []string
	for field, value := range config.OutputFormats[formatName] {
		if field == "basename" {
			value = name
		}
		format = append(format, fmt.Sprintf("HUGO_OUTPUTFORMATS_%s_%s=%v", strings.ToUpper(formatName), strings.ToUpper(field), value))
	}
	cmd, err := o.command(
		append(format,
			"HUGO_OUTPUTS="+string(outputsJSON),
			"HUGO_SEGMENTS="+segments,
			"HUGO_MINIFY_MINIFYOUTPUT=false", // would treat the JSON as HTML
		),
		append(flags, "--renderSegments", formatName)...,
	)
	if err != nil {
		return "", err
	}
	if log, err := cmd.CombinedOutput(); err != nil {
		if bytes.Contains(log, []byte(`unknown output format "`+formatName+`"`)) {
			return "", errors.New("site configuration: module.imports: the site does not import the hugo-podcasts module")
		}
		return "", fmt.Errorf("hugo cannot %s: %w\n%s", purpose, err, log)
	}
	return name + ".html", nil
}

// takeFiles reads and removes all files with a name from renderFormat. Every
// language writes one, but only the first site's has content. With
// defaultContentLanguageInSubdir they are all below language directories.
func takeFiles(destination, name string, read func([]byte) error) error {
	files, err := listFiles(os.DirFS(destination))
	if err != nil {
		return err
	}
	for _, f := range files {
		if path.Base(f.path) != name {
			continue
		}
		file := filepath.Join(destination, filepath.FromSlash(f.path))
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := read(b); err != nil {
			return err
		}
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	return nil
}

// copyStatic lets Hugo write only the static files of the site and its modules.
func (o *Options) copyStatic(destination string) error {
	flags, err := o.buildFlags(destination)
	if err != nil {
		return err
	}
	cmd, err := o.command([]string{"HUGO_SEGMENTS=" + segments}, append(flags, "--renderSegments", staticFormat)...)
	if err != nil {
		return err
	}
	if log, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("hugo cannot copy the static files: %w\n%s", err, log)
	}
	return nil
}

func (o *Options) render(destination string) error {
	flags, err := o.buildFlags(destination)
	if err != nil {
		return err
	}
	cmd, err := o.command(nil, append(flags, "--printPathWarnings")...)
	if err != nil {
		return err
	}
	log, err := cmd.CombinedOutput()
	fmt.Fprintf(o.Log, "%s", log)
	if err != nil {
		return fmt.Errorf("hugo cannot render the site: %w", err)
	}
	for line := range strings.Lines(string(log)) {
		if strings.Contains(line, "Duplicate target paths") {
			return errors.New("hugo wrote an output file more than once: " + strings.TrimSpace(line))
		}
	}
	return nil
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return !errors.Is(err, fs.ErrNotExist)
}
