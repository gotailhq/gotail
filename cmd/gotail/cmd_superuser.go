package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gotail/core/auth"
)

var (
	suEmail    string
	suPassword string
	suFirst    string
	suLast     string
)

var superuserCmd = &cobra.Command{
	Use:   "createsuperuser",
	Short: "Create an admin (superuser) account",
	RunE:  runCreatesuperuser,
}

func init() {
	superuserCmd.Flags().StringVar(&suEmail, "email", "", "email address")
	superuserCmd.Flags().StringVar(&suPassword, "password", "", "password")
	superuserCmd.Flags().StringVar(&suFirst, "first-name", "", "first name")
	superuserCmd.Flags().StringVar(&suLast, "last-name", "", "last name")
	rootCmd.AddCommand(superuserCmd)
}

func runCreatesuperuser(cmd *cobra.Command, args []string) error {
	in := bufio.NewScanner(os.Stdin)
	ask := func(prompt string) string {
		fmt.Fprintf(cmd.OutOrStdout(), "%s", prompt)
		if !in.Scan() {
			return ""
		}
		return strings.TrimSpace(in.Text())
	}

	email := suEmail
	if email == "" {
		email = ask("Email: ")
	}
	password := suPassword
	if password == "" {
		password = ask("Password: ")
	}
	first := suFirst
	if first == "" {
		first = ask("First name: ")
	}
	last := suLast
	if last == "" {
		last = ask("Last name: ")
	}
	if email == "" || password == "" {
		return fmt.Errorf("email and password are required")
	}

	db, err := openAppDB(cmd)
	if err != nil {
		return err
	}
	defer closeDB(db)

	user, err := auth.CreateSuperuser(db, email, password, first, last)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "created superuser %s (id %d)\n", user.Email, user.ID)
	return nil
}
