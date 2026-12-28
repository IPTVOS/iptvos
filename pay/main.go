// Command iptvos-pay stands between IPTV OS and an unmodified Bitcart: it
// gives every store its own key, refuses private keys, and signs webhooks.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func main() {
	var err error
	switch a := os.Args[1:]; {
	case len(a) == 0:
		err = serve()
	case a[0] == "import-syncinfo" && len(a) == 1:
		err = importChains(dataDir(), os.Stdin, time.Now())
	case a[0] == "compare-backup" && len(a) == 2:
		err = compareBackup(env("PAY_SOURCE", "/source"), dataDir(), a[1], os.Stdout)
	case a[0] == "import-recovery" && len(a) == 1:
		err = importRecovery(dataDir(), os.Stdin, time.Now())
	case a[0] == "verify-backup" && len(a) == 1:
		err = verifyBackup(dataDir(), os.Stdout)
	case a[0] == "ready" && len(a) == 1:
		err = adminCommand("/admin/v1/ready", nil, "status")
	case a[0] == "pair":
		err = adminCommand("/admin/v1/pairing-codes", map[string]string{"ref": strings.Join(a[1:], " ")}, "code")
	case a[0] == "wallet-key" && len(a) == 2:
		err = adminCommand("/admin/v1/stores/"+url.PathEscape(a[1])+"/wallet-key", nil, "wallet_key")
	case a[0] == "reset-passkeys" && len(a) == 2:
		err = adminCommand("/admin/v1/users/"+url.PathEscape(a[1])+"/reset-passkeys", nil, "status")
	default:
		err = errors.New("usage: iptvos-pay [ready | import-syncinfo | verify-backup | compare-backup <archive-time> | import-recovery | pair [note] | wallet-key <store id> | reset-passkeys <username>]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "iptvos-pay:", err)
		os.Exit(1)
	}
}

// secrets are made on the first start and kept in the data directory.
type secrets struct {
	AdminKey string `json:"admin_key"`
	Hook     string `json:"hook"`
	Email    string `json:"bitcart_email"`
	Password string `json:"bitcart_password"`
	Token    string `json:"bitcart_token"`
}

func dataDir() string { return env("PAY_DATA", "/data") }

func loadSecrets() (*secrets, error) {
	p := filepath.Join(dataDir(), "secrets.json")
	b, err := os.ReadFile(p)
	var s secrets
	if err == nil {
		return &s, json.Unmarshal(b, &s)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s = secrets{AdminKey: token(32), Hook: token(32), Password: token(24)}
	return &s, s.save()
}

func (s *secrets) save() error {
	p := filepath.Join(dataDir(), "secrets.json")
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Sync(), f.Close(), os.Rename(p+".new", p), syncDir(dataDir()))
}

func serve() error {
	cfg := config{HookURL: strings.TrimRight(env("PAY_HOOK_URL", "http://iptvos-pay:8080"), "/"), CheckoutURL: strings.TrimRight(env("PAY_CHECKOUT_URL", ""), "/"),
		Coins: map[string]bool{}, PrivateHooks: env("PAY_PRIVATE_WEBHOOKS", "") == "true"}
	cfg.PublicOrigin = strings.TrimRight(env("PAY_PUBLIC_ORIGIN", ""), "/")
	if cfg.PublicOrigin != "" && !validBrandOrigin(cfg.PublicOrigin) {
		return errors.New("PAY_PUBLIC_ORIGIN must be an HTTPS origin")
	}
	if !webURL(cfg.HookURL) || !webURL(cfg.CheckoutURL) {
		return errors.New("set PAY_CHECKOUT_URL")
	}
	for _, c := range strings.Split(env("PAY_COINS", "btc"), ",") {
		cfg.Coins[strings.ToLower(strings.TrimSpace(c))] = true
	}
	j, err := openJournal(filepath.Join(dataDir(), "journal"))
	if err != nil {
		return err
	}
	defer j.close()
	sec, err := loadSecrets()
	if err != nil {
		return err
	}
	cfg.AdminKey = sec.AdminKey
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b := newBitcart(env("PAY_BITCART_URL", "http://backend:8000"))
	b.token.Store(env("PAY_BITCART_TOKEN", sec.Token))
	s := &server{cfg: cfg, j: j, b: b, hook: sec.Hook, hc: hookClient(cfg.PrivateHooks), now: time.Now, wake: make(chan struct{}, 1),
		priceHosts: [3]string{"https://api.coingecko.com", "https://api.coinbase.com", "https://api.kraken.com"}}
	if err := s.configureHosted(env("PAY_HOSTED_STORE", "")); err != nil {
		return err
	}
	if mode := env("PAY_TESTNET", ""); mode == "true" || mode == "false" {
		s.console, err = configuredConsole(dataDir(), mode == "false", cfg)
		if err != nil {
			return err
		}
	}
	go func() {
		if b.token.Load().(string) == "" && !firstStart(ctx, b, sec) {
			return
		}
		if s.console != nil {
			go s.backfillConsole(ctx)
			if s.console.BuyerMail {
				go s.customerWorker(ctx)
			}
			if s.console.mail != nil {
				go s.mailWorker(ctx)
			}
		}
		if s.collector != "" {
			go s.hostedWorker(ctx)
		}
		s.run(ctx)
	}()
	srv := &http.Server{Addr: env("PAY_LISTEN", ":8080"), Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	slog.Info("iptvos-pay is listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// firstStart waits for Bitcart and takes its administrator account.
func firstStart(ctx context.Context, b *bitcart, sec *secrets) bool {
	sec.Email = env("PAY_BITCART_EMAIL", "")
	if sec.Email == "" {
		slog.Error("set PAY_BITCART_EMAIL for the first start")
		return false
	}
	if err := sec.save(); err != nil { // the password is on disk before it is used
		slog.Error("secrets not saved", "error", err.Error())
		return false
	}
	for {
		tok, err := b.bootstrap(ctx, sec.Email, sec.Password, env("PAY_HOOK_HOST", "iptvos-pay"))
		if err == nil {
			sec.Token = tok
			if err := sec.save(); err != nil {
				slog.Error("token not saved", "error", err.Error())
				return false
			}
			b.token.Store(tok)
			slog.Info("Bitcart is connected")
			return true
		}
		if st := bitcartStatus(err); st >= 400 && st < 500 {
			slog.Error("Bitcart already has an administrator: set PAY_BITCART_TOKEN", "error", err.Error())
			return false
		}
		slog.Info("waiting for Bitcart", "error", err.Error())
		select {
		case <-ctx.Done():
			return false
		case <-time.After(3 * time.Second):
		}
	}
}

// adminCommand asks the running service and prints one field of the answer.
func adminCommand(path string, in any, field string) error {
	b, err := os.ReadFile(filepath.Join(dataDir(), "secrets.json"))
	if err != nil {
		return err
	}
	var sec secrets
	if err := json.Unmarshal(b, &sec); err != nil {
		return err
	}
	body, _ := json.Marshal(in)
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1"+env("PAY_LISTEN", ":8080")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+sec.AdminKey)
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&out)
	v, ok := out[field].(string)
	if !ok {
		return fmt.Errorf("refused: HTTP %d", res.StatusCode)
	}
	fmt.Println(v)
	return nil
}
