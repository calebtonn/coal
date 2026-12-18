package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func init() { register(verifyCmd) }

// verifyCmd is coal verify (#57). It reports and changes nothing: COAL
// never deletes or repairs a body on its own.
func verifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Check every stored artifact body against its SHA-256 (changes nothing)",
		Long: "Hashes every artifact body a manifest refers to and lists bodies that were changed after\n" +
			"COAL stored them, bodies that are missing, and bodies no manifest refers to. It exits 1 when\n" +
			"a body is changed or missing. It changes nothing. To restore a changed body, add the original\n" +
			"file again with coal add; COAL moves the changed copy to trash/ and stores the original.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, _, err := openApp("")
			if err != nil {
				return err
			}
			defer a.Close()
			r, err := a.Store.Verify()
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			for _, h := range r.Mismatched {
				fmt.Fprintf(w, "changed  %s\n", h)
			}
			for _, h := range r.Missing {
				fmt.Fprintf(w, "missing  %s\n", h)
			}
			for _, h := range r.Unreadable {
				fmt.Fprintf(w, "error    %s\n", h)
			}
			for _, h := range r.Orphaned {
				fmt.Fprintf(w, "orphan   %s\n", h)
			}
			fmt.Fprintf(w, "checked %d bodies: %d changed, %d missing, %d unreadable, %d not referred to by any manifest\n",
				r.Checked, len(r.Mismatched), len(r.Missing), len(r.Unreadable), len(r.Orphaned))
			if !r.OK() {
				return errors.New("some artifact bodies are changed, missing or unreadable; see the list above")
			}
			return nil
		},
	}
}
