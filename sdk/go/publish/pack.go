// Package publish builds deterministic Sol app artifacts from a clean staging
// directory. It never runs the app, reads a channel key or contacts a server.
package publish

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/apv022/sol/internal/channels"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

// Pack writes an uncompressed sol-app tar. Pack only a reviewed staging tree:
// every regular file in it is public. Discard the output on any error.
func Pack(w io.Writer, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tree := root.FS()
	if st, err := root.Lstat("app.json"); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return errors.New("need a regular app.json up to 1 MiB")
	}
	data, err := root.ReadFile("app.json")
	if err != nil {
		return err
	}
	m, err := sol.ParseManifest(data)
	if err != nil {
		return err
	}
	if _, err = cliupdate.Compare(m.Version, m.Version); err != nil {
		return err
	}
	if m.Updates == nil || m.Updates.Format != "sol-app" || m.Updates.Publisher == "install" || strings.HasPrefix(m.Exec, "external") || !fs.ValidPath(m.Exec) {
		return errors.New("expected an executable inside the stage and a declared sol-app publisher fingerprint")
	}
	tw := tar.NewWriter(w)
	var size int64
	var count int
	var executable bool
	// fs.WalkDir is lexical. Normalize timestamps, owner and permissions so the
	// same staged bytes are portable across build machines and umasks.
	err = fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		lower := strings.ToLower(d.Name())
		if strings.HasPrefix(lower, ".") || strings.ContainsAny(name, "\\:\r\n\t") || strings.HasSuffix(lower, ".key") || strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".jks") || strings.HasSuffix(lower, ".keystore") || strings.HasSuffix(lower, ".p12") {
			return fmt.Errorf("refusing hidden, unsafe or private file %q", name)
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		count++
		size += info.Size()
		if !info.Mode().IsRegular() || count > channels.MaxEntries || size > channels.MaxArtifactSize {
			return fmt.Errorf("unsupported file or size limit at %q", name)
		}
		h := tar.Header{Name: name, Mode: 0644, Size: info.Size(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if name == m.Exec {
			if info.Size() == 0 {
				return errors.New("empty executable")
			}
			h.Mode = 0755
			executable = true
		} else if info.Mode()&0100 != 0 {
			h.Mode = 0755
		}
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.CopyN(tw, f, info.Size())
		return err
	})
	if err != nil {
		return err
	}
	if !executable {
		return errors.New("missing manifest executable")
	}
	return tw.Close()
}
