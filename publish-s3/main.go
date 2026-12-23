// Command publish-s3 uploads the S3 files of a built hugo-podcasts site to a
// bucket. It never overwrites and never deletes an object.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/publish-s3/internal/publish"
)

const usage = `Usage: publish-s3 <command> [flags]

Commands:
  compare  read the media files and report what upload would do; writes nothing
  upload   store the S3 files that are not in the bucket yet

Build the production site first. Credentials come from the usual AWS environment
variables and profiles, and so do the region and endpoint if not given as flags.

Exit status: 0 every file is in the bucket, 1 error or conflict, 2 usage,
3 compare only: uploads are needed.

Flags:
`

// Limits of --part-size in MiB. A part is held in memory.
const minPartSize, maxPartSize = 5, 512

func main() {
	// The HTTP client of Go logs unexpected bytes from a service as they are.
	log.SetOutput(io.Discard)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, a second one kills the process as usual.
	context.AfterFunc(ctx, stop)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	o := publish.Options{Out: stdout, Log: stderr}
	flags := flag.NewFlagSet("publish-s3", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	flags.StringVar(&o.Site, "site", ".", "site `directory`")
	flags.StringVar(&o.Inventory, "inventory", "", "inventory `file` (default <site>/build/podcasts/production/inventory.json)")
	flags.StringVar(&o.MediaRoot, "media-root", "", "read media from this `directory` instead of the one that the site was built with")
	flags.StringVar(&o.Bucket.Bucket, "bucket", "", "bucket `name`")
	flags.StringVar(&o.Bucket.Region, "region", "", "`region` of the bucket; auto for R2")
	flags.StringVar(&o.Bucket.Endpoint, "endpoint", "", "`URL` of an S3-compatible service")
	flags.BoolVar(&o.Bucket.PathStyle, "path-style", false, "put the bucket name into the path, not into the host name")
	flags.StringVar(&o.Bucket.CheckKey, "check-key", ".hugo-podcasts/write-check", "object `key` of the check that the service never overwrites")
	partSize := flags.Int64("part-size", 16, "size of an upload part in `MiB`, 5 to 512")

	if len(args) == 0 {
		flags.Usage()
		return 2
	}
	command := args[0]
	var action func(context.Context, publish.Options) error
	switch command {
	case "compare":
		action = publish.Compare
	case "upload":
		action = publish.Upload
	case "help", "-h", "--help":
		flags.Usage()
		return 0
	default:
		fmt.Fprintf(stderr, "publish-s3: unknown command %q\n", command)
		flags.Usage()
		return 2
	}
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "publish-s3: unexpected argument %q\n", flags.Arg(0))
		return 2
	}
	if *partSize < minPartSize || *partSize > maxPartSize {
		fmt.Fprintf(stderr, "publish-s3: --part-size must be from %d to %d MiB\n", minPartSize, maxPartSize)
		return 2
	}
	o.PartSize = *partSize << 20
	if err := media.CheckPath(o.Bucket.CheckKey); err != nil {
		fmt.Fprintf(stderr, "publish-s3: --check-key: %v\n", err)
		return 2
	}
	if o.Inventory == "" {
		o.Inventory = filepath.Join(o.Site, "build", "podcasts", "production", "inventory.json")
	}

	err := action(ctx, o)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, publish.ErrUploadsNeeded):
		return 3
	case errors.Is(err, publish.ErrNoBucket):
		fmt.Fprintf(stderr, "publish-s3: %v\n", err)
		return 2
	}
	fmt.Fprintln(stderr, err)
	return 1
}
