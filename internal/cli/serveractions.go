package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/cloudxino/cloudxino-go"
	"github.com/spf13/cobra"
)

func (a *app) serverRebuildCmd() *cobra.Command {
	var (
		req                cloudxino.RebuildMC2Request
		loginMethod        string
		sshKeys            []string
		passwordStdin, yes bool
		wait               bool
		timeout            time.Duration
	)
	cmd := &cobra.Command{
		Use:   "rebuild SERVER --image IMAGE",
		Short: "Wipe a server's disk and install an image fresh (keeps IP, size, backups, firewalls, volumes)",
		Example: `  cxctl server rebuild web-1 --image ubuntu-24.04 --ssh-key laptop --wait
  cxctl server rebuild web-1 --image debian-13 --login-method password --password-stdin`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if req.Image == "" {
				return usagef("--image is required")
			}
			ctx := cmd.Context()
			v, err := a.findServer(ctx, args[0])
			if err != nil {
				return err
			}
			if loginMethod != "" {
				m := cloudxino.RebuildMC2RequestLoginMethod(loginMethod)
				req.LoginMethod = &m
			}
			if len(sshKeys) > 0 {
				ids, err := a.sshKeyIDs(ctx, sshKeys)
				if err != nil {
					return err
				}
				req.SshKeyIds = &ids
			}
			if passwordStdin {
				pw, err := readSecret(a.in, a.errOut, "Root password (not shown): ")
				if err != nil {
					return err
				}
				req.Password = &pw
			}
			if err := a.confirm(yes, fmt.Sprintf("Rebuilding %s erases everything on its disk", s(v.Name))); err != nil {
				return err
			}
			c, _ := a.api()
			res, err := c.Servers.Rebuild(ctx, v.Id, req)
			if err != nil {
				return err
			}
			if !wait {
				a.done("%s: %s", s(v.Name), orDash(res.Message))
				if a.output != "table" {
					return a.printObject(v.Id, nil, res)
				}
				return nil
			}
			out, err := c.Servers.WaitReady(ctx, v.Id, a.waitOpts(timeout))
			if err != nil {
				return err
			}
			return a.printServer(out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Image, "image", "", "OS image (required; see: cxctl server images)")
	f.StringSliceVar(&sshKeys, "ssh-key", nil, "saved SSH key (ID, name or fingerprint) to put on it; repeatable")
	f.StringVar(&loginMethod, "login-method", "", "key or password")
	f.BoolVar(&passwordStdin, "password-stdin", false, "read the root password from standard input (with --login-method password)")
	f.BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	f.BoolVar(&wait, "wait", false, "wait until the rebuild has finished")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) serverSnapshotCmd() *cobra.Command {
	var name string
	var wait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:     "snapshot SERVER",
		Short:   "Take a backup of a server now",
		Example: `  cxctl server snapshot web-1 --name before-upgrade --wait`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := a.findServer(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			b, err := c.Servers.Snapshot(ctx, v.Id, name)
			if err != nil {
				return err
			}
			if wait {
				if b, err = c.Backups.WaitCompleted(ctx, b.Id, a.waitOpts(timeout)); err != nil {
					return err
				}
			}
			return a.printBackup(b)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "backup name (default: snap-SERVER)")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until the backup is complete")
	cmd.Flags().DurationVar(&timeout, "timeout", 60*time.Minute, "how long --wait waits")
	return cmd
}

func (a *app) serverBackupPolicyCmd() *cobra.Command {
	var daily bool
	var keepDays int
	cmd := &cobra.Command{
		Use:   "backup-policy SERVER --daily=true|false",
		Short: "Turn daily backups of a server on or off",
		Example: `  cxctl server backup-policy web-1 --daily --keep-days 14
  cxctl server backup-policy web-1 --daily=false`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("daily") {
				return usagef("--daily is required (--daily or --daily=false)")
			}
			ctx := cmd.Context()
			v, err := a.findServer(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			pol, err := c.Servers.SetBackupPolicy(ctx, v.Id, daily, keepDays)
			if err != nil {
				return err
			}
			return a.printObject(v.Id, [][2]string{
				{"Server", s(v.Name)}, {"Daily backups", strconv.FormatBool(pol.Daily)},
				{"Keep days", strconv.Itoa(pol.KeepDays)}, {"Hour (UTC)", strconv.Itoa(pol.HourUTC)},
			}, pol)
		},
	}
	cmd.Flags().BoolVar(&daily, "daily", false, "take a backup every day")
	cmd.Flags().IntVar(&keepDays, "keep-days", 0, "how many days to keep daily backups (default: unchanged)")
	return cmd
}

func (a *app) serverLoginMethodCmd() *cobra.Command {
	var passwordStdin bool
	cmd := &cobra.Command{
		Use:   "login-method SERVER key|password",
		Short: "Switch root login between SSH keys only and a password",
		Example: `  cxctl server login-method web-1 key
  echo "$ROOT_PASSWORD" | cxctl server login-method web-1 password --password-stdin`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method := args[1]
			if method != "key" && method != "password" {
				return usagef("login method must be key or password")
			}
			req := cloudxino.LoginMethodRequest{LoginMethod: cloudxino.LoginMethodRequestLoginMethod(method)}
			if method == "password" {
				if !passwordStdin {
					return usagef("give the new root password with --password-stdin")
				}
				pw, err := readSecret(a.in, a.errOut, "Root password (not shown): ")
				if err != nil {
					return err
				}
				req.Password = &pw
			}
			ctx := cmd.Context()
			v, err := a.findServer(ctx, args[0])
			if err != nil {
				return err
			}
			c, _ := a.api()
			if err := c.Servers.SetLoginMethod(ctx, v.Id, req); err != nil {
				return err
			}
			a.done("%s: root login is now by %s.", s(v.Name), method)
			return nil
		},
	}
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "read the root password from standard input")
	return cmd
}
