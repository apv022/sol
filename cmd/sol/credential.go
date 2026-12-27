package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/apv022/sol/internal/cli"
	"github.com/apv022/sol/internal/fsutil"
)

const credentialUsage = `sol gateway credential --output NEW_DIRECTORY [--json]
Generate a private relay token offline under a trusted, unsynced parent.
Keep the access file private. Send only the reported digest to both grants
as --access-hash. No daemon connection or route changes.`

// credentialCmd keeps the token entirely outside action arguments, output and
// daemon state. Like the browser, hash the 64 ASCII hex characters themselves.
func credentialCmd(args []string, out, diagnostic io.Writer) int {
	fs := flag.NewFlagSet("gateway credential", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("output", "", "new private directory")
	machine := fs.Bool("json", false, "print JSON")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, credentialUsage)
		return cli.ExitOK
	}
	if err != nil || fs.NArg() != 0 || *dir == "" {
		fmt.Fprintln(diagnostic, credentialUsage)
		return cli.ExitUsage
	}
	if os.Getenv("SOL_AGENT_KEY") != "" || os.Getenv("SOL_APP_TOKEN") != "" {
		fmt.Fprintln(diagnostic, "Credential generation requires the local owner.")
		return cli.ExitUsage
	}
	if err := writeCredential(*dir, *machine, out); err != nil {
		fmt.Fprintln(diagnostic, "sol gateway credential:", err)
		return cli.ExitError
	}
	return cli.ExitOK
}

func writeCredential(output string, machine bool, out io.Writer) error {
	dir, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	// The directory is the exclusive claim. Never reuse an existing directory
	// or follow a symlink at the requested output, even when it looks empty.
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "access")
	var entropy [32]byte
	rand.Read(entropy[:])
	token := make([]byte, hex.EncodedLen(len(entropy)))
	hex.Encode(token, entropy[:])
	if err := fsutil.WriteFileAtomic(path, token, 0600); err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(token))
	if machine {
		return json.NewEncoder(out).Encode(map[string]string{"access_hash": hash, "token_file": path})
	}
	_, err = fmt.Fprintf(out, "Private file %q\n--access-hash %s\n", path, hash)
	return err
}
