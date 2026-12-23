package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// The move of Main to another server (#147): `iptvos move …`. The secrets
// come in the environment of this one process (the host command reads them
// from the terminal): the backup's passphrase (EnvMovePassphrase) and the
// move code (EnvMoveCode). The code the old Main makes is printed once.
const (
	EnvMovePassphrase = "IPTVOS_MOVE_PASSPHRASE"
	EnvMoveCode       = "IPTVOS_MOVE_CODE"
)

// InstallURL is the installer the new server runs.
const InstallURL = "https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh"

// InstallCommand is the new server's one line (the panel's Move Main page
// builds the same in lib/move.ts): the installer with the new server's
// address, the backup and, while the repository is private, the release
// token's file – a path only, the token itself is copied by the operator.
func InstallCommand(addr, backupName string, releaseToken bool) string {
	cmd := "curl -fsSL " + InstallURL + " | sudo bash -s -- --ip " + addr + " --restore /root/" + backupName
	if releaseToken {
		cmd += " --release-token-file /root/release-token"
	}
	return cmd
}

type moveAnswer struct {
	Move *struct {
		ID         string     `json:"id"`
		State      string     `json:"state"`
		Expires    time.Time  `json:"expires_at"`
		NewAddress string     `json:"new_address"`
		SourceURL  string     `json:"source_url"`
		Backup     string     `json:"backup"`
		Voided     bool       `json:"voided"`
		Failures   int        `json:"failures"`
		MovedAt    *time.Time `json:"moved_at"`
		NewURL     string     `json:"new_url"`
		NewPanel   string     `json:"new_panel"`
		Told       int        `json:"told"`
		ArrivedAt  *time.Time `json:"arrived_at"`
	} `json:"move"`
	Source        bool `json:"source"`
	Engine        bool `json:"engine"`
	ReleaseToken  bool `json:"release_token"`
	BackupRunning bool `json:"backup_running"`
	BackupFile    *struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"backup_file"`
	BackupError string `json:"backup_error"`
	BackupDir   string `json:"backup_dir"`
	Servers     []struct {
		Name      string `json:"name"`
		Connected bool   `json:"connected"`
		Reached   bool   `json:"reached"`
		Protocol  int    `json:"protocol"`
	} `json:"servers"`
}

func (c *Ctl) move(ctx context.Context, args []string) error {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status", "":
		return c.moveStatus(ctx)
	case "start":
		if len(args) != 2 {
			return usage("move start <new server's IP or name>")
		}
		return c.moveStart(ctx, args[1])
	case "cancel":
		if err := c.call(ctx, "POST", "/api/admin/move/cancel", nil, nil); err != nil {
			return err
		}
		c.done("The move is cancelled; its code no longer works. The backup made for it stays (Maintenance › Backups).")
		return nil
	case "finish":
		return c.moveFinish(ctx)
	case "mark-moved":
		if len(args) != 2 {
			return usage("move mark-moved <new panel's address, https://…>")
		}
		return c.moveMarkMoved(ctx, args[1])
	}
	return usage("move status | start <address> | cancel | finish | mark-moved <address>")
}

func (c *Ctl) moveGet(ctx context.Context) (*moveAnswer, error) {
	var a moveAnswer
	if err := c.call(ctx, "GET", "/api/admin/move", nil, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (c *Ctl) moveStatus(ctx context.Context) error {
	a, err := c.moveGet(ctx)
	if err != nil {
		return err
	}
	if c.JSON {
		return c.emit(a)
	}
	m := a.Move
	switch {
	case m == nil:
		c.printf("No move of Main. To move this panel to another server: sudo iptvos move start <new server's IP> (or Maintenance › Move Main).\n")
	case m.State == "moved":
		c.printf("%s This panel moved to %s (%s). It takes no viewers and no changes.\n", c.paint(cYellow, "!!"), m.NewPanel, m.NewURL)
		c.printf("  Load balancers told: %d. Remove IPTV OS from this server once the new one runs: sudo iptvos uninstall\n", m.Told)
	case m.State == "arrived":
		c.printf("This panel is the new Main: the old one (%s) handed over", m.SourceURL)
		if m.ArrivedAt != nil {
			c.printf(" at %s", m.ArrivedAt.In(c.Loc).Format("2006-01-02 15:04"))
		}
		c.printf(".\n")
		c.moveServers(a)
	case a.Source:
		c.printf("A move to %s is prepared on this panel (the code works until %s).\n", m.NewAddress, m.Expires.In(c.Loc).Format("2006-01-02 15:04"))
		if m.Voided {
			c.printf("  %s too many wrong codes: prepare it again (sudo iptvos move start %s)\n", c.paint(cRed, "xx"), m.NewAddress)
		}
		c.moveBackup(a)
	default:
		c.printf("This panel was restored from the backup of a move (from %s).\n", m.SourceURL)
		c.printf("  Next step: sudo iptvos move finish   (asks for the move code the old Main showed)\n")
	}
	return nil
}

func (c *Ctl) moveBackup(a *moveAnswer) {
	m := a.Move
	switch {
	case a.BackupFile != nil:
		c.printf("  Backup:  %s/%s (%s)\n", a.BackupDir, a.BackupFile.Name, humanBytes(a.BackupFile.Size))
		c.printf("  Copy it to the new server's /root/ (scp), then run there:\n\n    %s\n\n", InstallCommand(m.NewAddress, m.Backup, a.ReleaseToken))
		if a.ReleaseToken {
			c.printf("  Copy /etc/iptvos/release-token of this server to the new server's /root/release-token first (it is never shown).\n")
		}
		c.printf("  Then, on the new server: sudo iptvos move finish\n")
	case a.BackupError != "":
		c.printf("  %s the backup failed: %s – prepare the move again\n", c.paint(cRed, "xx"), a.BackupError)
	default:
		c.printf("  Backup: being made (%s)…\n", m.Backup)
	}
}

func (c *Ctl) moveServers(a *moveAnswer) {
	if len(a.Servers) == 0 {
		return
	}
	rows := [][]string{}
	for _, s := range a.Servers {
		st := c.paint(cRed, "not yet")
		if s.Reached {
			st = c.paint(cGreen, "connected")
		}
		hint := ""
		if !s.Reached && s.Protocol > 0 && s.Protocol < 24 {
			hint = "agent too old for the automatic switch: on it, sudo iptvos main-address <this panel's address>"
		}
		rows = append(rows, []string{s.Name, st, hint})
	}
	c.table([]string{"LOAD BALANCER", "HERE", ""}, rows)
}

func (c *Ctl) moveStart(ctx context.Context, addr string) error {
	pass := os.Getenv(EnvMovePassphrase)
	if pass == "" {
		return errors.New("no backup passphrase given (sudo iptvos move start asks for it)")
	}
	var out struct {
		Code string `json:"code"`
		Move struct {
			NewAddress string `json:"new_address"`
			Backup     string `json:"backup"`
		} `json:"move"`
	}
	if err := c.call(ctx, "POST", "/api/admin/move", map[string]string{"new_address": addr, "passphrase": pass}, &out); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
			return fmt.Errorf("%s – next step: check the address and the passphrase (Maintenance › Backups)", ae.Error())
		}
		return err
	}
	if c.JSON {
		return c.emit(out)
	}
	c.done("Move to %s prepared; its backup is being made (%s).", out.Move.NewAddress, out.Move.Backup)
	c.printf("\n  Move code: %s\n\n", c.paint(cBold, out.Code))
	c.printf("Copy it now: it is not shown again. It works for 24 hours, on the new server only: sudo iptvos move finish\n")
	// the backup: wait for it, then the next steps
	for i := 0; i < 720; i++ {
		a, err := c.moveGet(ctx)
		if err != nil {
			return err
		}
		if a.BackupFile != nil || a.BackupError != "" {
			c.printf("\n")
			c.moveBackup(a)
			if a.BackupError != "" {
				return errors.New("the backup failed")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(moveWait):
		}
	}
	return errors.New("the backup takes longer than an hour: sudo iptvos move status shows it when it is done")
}

// moveWait: between two looks at the move's backup (tests: shorter).
var moveWait = 5 * time.Second

func (c *Ctl) moveFinish(ctx context.Context) error {
	code := strings.TrimSpace(os.Getenv(EnvMoveCode))
	if code == "" {
		return errors.New("no move code given (sudo iptvos move finish asks for it)")
	}
	var out struct {
		Told    int `json:"told"`
		Servers int `json:"servers"`
	}
	if err := c.call(ctx, "POST", "/api/admin/move/claim", map[string]string{"code": code}, &out); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(out)
	}
	c.done("The old Main handed over: it takes no viewers any more. Load balancers told: %d of %d.", out.Told, out.Servers)
	c.printf("Next: point the panel's and the play domains' DNS records at this server; sudo iptvos move status shows which load balancers reached it.\n")
	return nil
}

func (c *Ctl) moveMarkMoved(ctx context.Context, panel string) error {
	var out struct {
		Told int `json:"told"`
	}
	if err := c.call(ctx, "POST", "/api/admin/move/finish", map[string]string{"panel_url": panel}, &out); err != nil {
		return err
	}
	c.done("This panel is marked as moved to %s: no viewers, no changes. Load balancers told: %d (each checks the new address first).", panel, out.Told)
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
