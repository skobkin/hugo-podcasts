// Command podcasts is the build helper of the hugo-podcasts module. It
// validates a site, prepares the data its templates need and checks the output.
// It never changes authored content and never uploads anything.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"git.skobk.in/skobkin/hugo-podcasts/internal/build"
)

const usage = `Usage: podcasts <command> [flags]

Commands:
  prepare     validate the site and write its catalog, inventory and feeds to build/podcasts/<profile>
  build       prepare, render with Hugo into build/podcasts/<profile>/public, add feeds and local media, verify
  copy-media  add feeds and local media to a site that you rendered with Hugo after prepare
  verify      check such a site
  serve       prepare a preview and serve it together with its local media

Flags:
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	o := &build.Options{Log: stderr}
	flags := flag.NewFlagSet("podcasts", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	flags.StringVar(&o.Site, "site", ".", "site `directory`")
	flags.StringVar(&o.Hugo, "hugo", "hugo", "Hugo `executable`")
	flags.BoolVar(&o.Preview, "preview", false, "include drafts, scheduled and expired content, and keep the results separate from production")
	flags.StringVar(&o.BaseURL, "base-url", "", "override the configured base `URL`")
	flags.StringVar(&o.Environment, "environment", "", "Hugo environment `name`")
	flags.StringVar(&o.Clock, "clock", "", "build as if it were this RFC 3339 `time`")
	flags.StringVar(&o.MediaRoot, "media-root", "", "read media from this `directory` instead of params.podcasts.media.root")
	flags.StringVar(&o.Bind, "bind", "127.0.0.1", "serve: `address` to listen on")
	output := flags.String("output", "", "copy-media, verify: `directory` with the rendered site (default <site>/public)")
	port := flags.Int("port", 1313, "serve: `port` of the development server")

	if len(args) == 0 {
		flags.Usage()
		return 2
	}
	command := args[0]
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "podcasts: unexpected argument %q\n", flags.Arg(0))
		return 2
	}

	var err error
	switch command {
	case "prepare":
		err = build.Prepare(o)
	case "build":
		var public string
		if public, err = build.Build(o); err == nil {
			fmt.Fprintln(stdout, public)
		}
	case "copy-media", "verify":
		if *output == "" {
			*output = filepath.Join(o.Site, "public")
		}
		if command == "copy-media" {
			err = build.CopyMedia(o, *output)
		} else {
			err = build.Verify(o, *output)
		}
	case "serve":
		err = build.Serve(o, *port)
	case "help", "-h", "--help":
		flags.Usage()
		return 0
	default:
		fmt.Fprintf(stderr, "podcasts: unknown command %q\n", command)
		flags.Usage()
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
