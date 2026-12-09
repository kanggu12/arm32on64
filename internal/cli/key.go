package cli

import (
	"bufio"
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
	c := &cobra.Command{
		Use:   "key",
		Short: "Show, export or import the key packed apps are signed with",
		Long: `Android updates an app only with one signed by the same key. Every app packed on
this computer is signed with its key, made on first use. Export it to keep it,
and import it on another computer to go on updating the same apps from there.`,
	}
	show := &cobra.Command{
		Use:   "show",
		Short: "Show the signing key's fingerprint and where it is kept",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := newService(g).KeyInfo(cmd.Context())
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), info)
			}
			w := cmd.OutOrStdout()
			if !info.Exists {
				fmt.Fprintf(w, "no key yet: the first pack makes one at %s\n", info.Path)
				return nil
			}
			fmt.Fprintf(w, "key        %s\n", info.Algorithm)
			fmt.Fprintf(w, "sha-256    %s\n", info.Fingerprint)
			fmt.Fprintf(w, "made       %s\n", info.Created.Local().Format("2006-01-02 15:04"))
			fmt.Fprintf(w, "kept at    %s\n", info.Path)
			return nil
		},
	}
	addJSON(show, g)
	var passwordFile string
	export := &cobra.Command{
		Use:   "export FILE",
		Short: "Write the signing key to a file, sealed with a password",
		Long: `export writes the signing key to FILE, encrypted with a password of at least 8
characters (asked for on the terminal, or read with --password-file or from
$` + PasswordEnv + `). It never writes over an existing file.`,
		Args: exactArgs(1, "the file to write"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pw, err := password(cmd, passwordFile, true)
			if err != nil {
				return err
			}
			if err := newService(g).ExportKey(cmd.Context(), args[0], pw); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "exported the signing key to %s\n", absPath(args[0]))
			return nil
		},
	}
	export.Flags().StringVar(&passwordFile, "password-file", "", "read the password from this file's first line")
	imp := &cobra.Command{
		Use:   "import FILE",
		Short: "Make an exported key this computer's signing key",
		Long: `import reads a key that export wrote and makes it this computer's signing key.
The key it replaces is kept beside it, ending in .old.`,
		Args: exactArgs(1, "the exported key file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pw, err := password(cmd, passwordFile, false)
			if err != nil {
				return err
			}
			svc := newService(g)
			if err := svc.ImportKey(cmd.Context(), args[0], pw); err != nil {
				return err
			}
			info, err := svc.KeyInfo(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "imported the signing key %s\n", info.Fingerprint)
			return nil
		},
	}
	imp.Flags().StringVar(&passwordFile, "password-file", "", "read the password from this file's first line")
	c.AddCommand(show, export, imp)
	return c
}

// password gets the password: from the file, the variable, or the terminal (twice for
// a new one, so that a typing slip is caught).
func password(cmd *cobra.Command, file string, confirm bool) (string, error) {
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		line, err := bufio.NewReader(f).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	if pw := os.Getenv(PasswordEnv); pw != "" {
		return pw, nil
	}
	if !isTerminal(os.Stdin) {
		return "", usageError{fmt.Errorf("no password: give --password-file or set %s", PasswordEnv)}
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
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
			return "", errors.New("the two passwords differ")
		}
	}
	return pw, nil
}
