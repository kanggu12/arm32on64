package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// PasswordEnv names a variable that holds the key's export password, for scripts.
const PasswordEnv = "ARM32ON64_KEY_PASSWORD"

// cmdKey shows, exports and imports the signing key.
func cmdKey(g *globals) *cobra.Command {
	// The group: its help says why the key matters, the commands below do the work.
	c := &cobra.Command{
		Use:   "key",
		Short: "Show, export or import the key packed apps are signed with",
		Long: `Android updates an app only with one signed by the same key. Every app packed on
this computer is signed with its key, made on first use. Export it to keep it,
and import it on another computer to go on updating the same apps from there.`,
	}
	// show: what the key is and where it lives, so a person knows what to back up.
	show := &cobra.Command{
		Use:   "show",
		Short: "Show the signing key's fingerprint and where it is kept",
		Long: `show prints the signing key's SHA-256 fingerprint, as apksigner prints it, when it
was made or imported here and the file it is kept in; packing makes one if there is none
yet.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Reading only: show never makes a key, so it is safe before the first pack.
			info, err := newService(g).KeyInfo(cmd.Context())
			if err != nil {
				return err
			}
			// A program gets every field, the missing key included, as JSON.
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), info)
			}
			w := cmd.OutOrStdout()
			// No key is not a failure: say where the first one will go.
			if !info.Exists {
				fmt.Fprintf(w, "no key yet: the first pack makes one at %s\n", info.Path)
				return nil
			}
			// Aligned labels, one fact a line, as the other read commands print.
			fmt.Fprintf(w, "key        %s\n", info.Algorithm)
			fmt.Fprintf(w, "sha-256    %s\n", info.Fingerprint)
			// Local time: the person reading it thinks in their own clock. The file's: a key imported was made before that.
			fmt.Fprintf(w, "here since %s\n", info.Created.Local().Format("2006-01-02 15:04"))
			fmt.Fprintf(w, "kept at    %s\n", info.Path)
			return nil
		},
	}
	addJSON(show, g)
	// Shared by export and import: only one of them runs at a time.
	var passwordFile string
	// export: an encrypted copy, to keep safe or carry to another computer.
	export := &cobra.Command{
		Use:   "export FILE",
		Short: "Write the signing key to a file, encrypted with a password",
		Long: `export writes the signing key to FILE, encrypted with a password of at least 8
characters (asked for on the terminal, or read with --password-file or from
$` + PasswordEnv + `). It never writes over an existing file.`,
		Args: exactArgs(1, "the file to write"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Asked twice on a terminal: a slip in a new password would lose the key.
			pw, err := password(cmd, passwordFile, true)
			if err != nil {
				return err
			}
			if err := newService(g).ExportKey(cmd.Context(), args[0], pw); err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), pathResult{Path: absPath(args[0])})
			}
			// The whole path: the person has to find the file to keep it.
			fmt.Fprintf(cmd.OutOrStdout(), "exported the signing key to %s\n", absPath(args[0]))
			return nil
		},
	}
	export.Flags().StringVar(&passwordFile, "password-file", "", "read the password from this file's first line")
	addJSON(export, g)
	// import: the key exported on another computer becomes this one's.
	imp := &cobra.Command{
		Use:   "import FILE",
		Short: "Make an exported key this computer's signing key",
		Long: `import reads a key that export wrote and makes it this computer's signing key.
The key it replaces is kept beside it as signing-key.pem.old, and the ones after that
as .old-2, .old-3 and so on.`,
		Args: exactArgs(1, "the exported key file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Asked once: a wrong password fails the import, nothing is lost.
			pw, err := password(cmd, passwordFile, false)
			if err != nil {
				return err
			}
			svc := newService(g)
			old, err := svc.ImportKey(cmd.Context(), args[0], pw)
			if err != nil {
				return err
			}
			// The fingerprint, to compare with key show on the computer it came from.
			info, err := svc.KeyInfo(cmd.Context())
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), importResult{Fingerprint: info.Fingerprint, Replaced: old})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "imported the signing key %s\n", info.Fingerprint)
			// Where the one before it is: the apps it signed need it for their updates.
			if old != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "the key it replaced is kept as %s\n", old)
			}
			return nil
		},
	}
	imp.Flags().StringVar(&passwordFile, "password-file", "", "read the password from this file's first line")
	addJSON(imp, g)
	// In the order a person meets them: look, keep, bring back.
	c.AddCommand(show, export, imp)
	return c
}

// password gets the password: from the file, the variable, or the terminal (twice for
// a new one, so that a typing slip is caught).
func password(cmd *cobra.Command, file string, confirm bool) (string, error) {
	// A file first: what a script gives on purpose wins over the environment.
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		// The first line only, so a file saved with a final newline still works.
		line, err := bufio.NewReader(f).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		// Windows editors end lines with \r\n: neither is part of the password.
		return strings.TrimRight(line, "\r\n"), nil
	}
	// The variable, for scripts that cannot write a file.
	if pw := os.Getenv(PasswordEnv); pw != "" {
		return pw, nil
	}
	// No terminal to ask on: say how to give one instead of waiting for input that never comes.
	if !isTerminal(os.Stdin) {
		return "", usageError{fmt.Errorf("no password: give --password-file or set %s", PasswordEnv)}
	}
	// The prompt on stderr, so that stdout stays the command's result.
	ask := func(prompt string) (string, error) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		// Not echoed: the password does not stay on the screen.
		b, err := readPassword(cmd.Context(), int(os.Stdin.Fd()))
		// The newline the unechoed Enter did not print.
		fmt.Fprintln(cmd.ErrOrStderr())
		return string(b), err
	}
	pw, err := ask("Password: ")
	if err != nil {
		return "", err
	}
	if confirm {
		again, err := ask("Password again: ")
		if err != nil {
			return "", err
		}
		if again != pw {
			return "", errors.New("the two passwords differ: type the same one twice")
		}
	}
	return pw, nil
}

// readPassword reads a line without showing it, or gives up when ctx ends: ctrl+c ends the
// context, and the read itself knows nothing of it.
func readPassword(ctx context.Context, fd int) ([]byte, error) {
	// How the terminal was, to put it back: a read given up leaves it without an echo.
	was, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	type line struct {
		b   []byte
		err error
	}
	read := make(chan line, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		read <- line{b, err}
	}()
	select {
	case l := <-read:
		return l.b, l.err
	case <-ctx.Done():
		term.Restore(fd, was)
		return nil, ctx.Err()
	}
}
