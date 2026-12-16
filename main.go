// mybankapi: read-only account tracking through Enable Banking.
package main

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	_ "modernc.org/sqlite"
)

const (
	apiURL = "https://api.enablebanking.com"
	usage  = `usage:
  mybankapi banks [NAME] [COUNTRY]  list available banks (default country: FR)
  mybankapi link NAME [COUNTRY]     authorize a bank (again when it expires)
  mybankapi sync [full]             fetch balances and transactions (full: reread all)
  mybankapi export                  write operations.csv
  mybankapi serve                   web UI and API (API_KEY sets the first key)
  mybankapi key NAME                create an API key and print it
  mybankapi web on|off              turn the web UI on or off (the API stays)
  mybankapi tui                     interactive view (local database)

The banque.db and operations.csv files are created in the data folder.`
)

var errUsage = errors.New(strings.TrimSuffix(usage, "."))

type bank struct {
	Name       string `json:"name"`
	Country    string `json:"country"`
	MaxConsent int    `json:"maximum_consent_validity"` // seconds
}

type account struct {
	UID       string `json:"uid"`
	Hash      string `json:"identification_hash"`
	Currency  string `json:"currency"`
	AccountID struct {
		IBAN string `json:"iban"`
	} `json:"account_id"`
}

type session struct {
	ValidUntil time.Time `json:"valid_until"`
	Accounts   []account `json:"accounts"`
}

type money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type party struct {
	Name string `json:"name"`
}

type transaction struct {
	Reference       string   `json:"entry_reference"`
	Amount          money    `json:"transaction_amount"`
	Indicator       string   `json:"credit_debit_indicator"`
	BookingDate     string   `json:"booking_date"`
	ValueDate       string   `json:"value_date"`
	TransactionDate string   `json:"transaction_date"`
	Status          string   `json:"status"`
	Creditor        *party   `json:"creditor"`
	Debtor          *party   `json:"debtor"`
	Remittance      []string `json:"remittance_information"`
}

type row struct {
	key, date, currency, label, status, raw string
	amount                                  float64
}

// dataDir is the folder of banque.db and operations.csv.
func dataDir() string {
	if dir := os.Getenv("MYBANKAPI_DATA"); dir != "" {
		return dir
	}
	if _, err := os.Stat("data/banque.db"); err == nil {
		return "data"
	}
	return "."
}

func configDir() (string, error) {
	if dir := os.Getenv("MYBANKAPI_CONFIG"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "enablebanking"), err
}

// token signs the RS256 JWT with the <app-id>.pem key.
func token() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	keys, _ := filepath.Glob(filepath.Join(dir, "*.pem"))
	if len(keys) != 1 {
		return "", fmt.Errorf("exactly one <app-id>.pem key is required in %s", dir)
	}
	data, err := os.ReadFile(keys[0])
	if err != nil {
		return "", err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return "", errors.New("unreadable PEM key")
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		key, _ = parsed.(*rsa.PrivateKey)
	} else {
		key, _ = x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	if key == nil {
		return "", errors.New("the key is not a valid RSA key")
	}
	now := time.Now().Unix()
	header, _ := json.Marshal(map[string]string{
		"typ": "JWT", "alg": "RS256", "kid": strings.TrimSuffix(filepath.Base(keys[0]), ".pem"),
	})
	claims, _ := json.Marshal(map[string]any{
		"iss": "enablebanking.com", "aud": "api.enablebanking.com", "iat": now, "exp": now + 3600,
	})
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signed + "." + enc.EncodeToString(sig), nil
}

func call(method, path string, query url.Values, body, out any) error {
	return callAs(nil, method, path, query, body, out)
}

// callAs adds the psu headers, which tell the bank that the user is present.
func callAs(psu http.Header, method, path string, query url.Values, body, out any) error {
	jwt, err := token()
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	target := apiURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		return err
	}
	maps.Copy(req.Header, psu)
	req.Header.Set("Authorization", "Bearer "+jwt)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	// No query nor headers here: they hold personal data.
	log.Printf("%s %s: %s (user present: %t)", method, path, resp.Status, len(psu) > 0)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s %.500s", method, path, resp.Status, data)
	}
	return json.Unmarshal(data, out)
}

func sessionsPath() (string, error) {
	dir, err := configDir()
	return filepath.Join(dir, "sessions.json"), err
}

func loadSessions() (map[string]session, error) {
	sessions := map[string]session{}
	path, err := sessionsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return sessions, nil
	}
	if err != nil {
		return nil, err
	}
	return sessions, json.Unmarshal(data, &sessions)
}

func saveSessions(sessions map[string]session) error {
	path, err := sessionsPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func banks(country string) ([]bank, error) {
	var out struct {
		Banks []bank `json:"aspsps"`
	}
	err := call("GET", "/aspsps", url.Values{"country": {country}}, nil, &out)
	return out.Banks, err
}

func cmdBanks(name, country string) error {
	list, err := banks(country)
	if err != nil {
		return err
	}
	// Alphabetical order, ignoring case and accents.
	order := collate.New(language.French, collate.IgnoreCase)
	slices.SortFunc(list, func(a, b bank) int { return order.CompareString(a.Name, b.Name) })
	for _, b := range list {
		if strings.Contains(strings.ToLower(b.Name), strings.ToLower(name)) {
			fmt.Printf("%s (%s) - max authorization %d days\n", b.Name, b.Country, b.MaxConsent/86400)
		}
	}
	return nil
}

// pendingLink is an authorization waiting for the address of its final page.
type pendingLink struct {
	Bank, URL, state string
	until            time.Time
}

func startLink(name, country string) (pendingLink, error) {
	var none pendingLink
	list, err := banks(country)
	if err != nil {
		return none, err
	}
	var found *bank
	for i := range list {
		if strings.EqualFold(list[i].Name, name) {
			found = &list[i]
		}
	}
	if found == nil {
		return none, errors.New("bank not found: check the exact name with \"banks\"")
	}
	var app struct {
		RedirectURLs []string `json:"redirect_urls"`
	}
	if err := call("GET", "/application", nil, nil, &app); err != nil {
		return none, err
	}
	if len(app.RedirectURLs) == 0 {
		return none, errors.New("the application has no redirect URL")
	}
	seconds := found.MaxConsent
	if seconds == 0 {
		seconds = 90 * 86400
	}
	until := time.Now().UTC().Add(time.Duration(seconds-60) * time.Second)
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return none, err
	}
	state := hex.EncodeToString(random)

	var auth struct {
		URL string `json:"url"`
	}
	err = call("POST", "/auth", nil, map[string]any{
		"access":       map[string]string{"valid_until": until.Format(time.RFC3339)},
		"aspsp":        map[string]string{"name": found.Name, "country": found.Country},
		"state":        state,
		"redirect_url": app.RedirectURLs[0],
		"psu_type":     "personal",
	}, &auth)
	return pendingLink{Bank: found.Name, URL: auth.URL, state: state, until: until}, err
}

// finishLink saves the session and returns the number of authorized accounts.
func finishLink(p pendingLink, address string) (int, error) {
	final, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return 0, err
	}
	q := final.Query()
	if q.Get("state") != p.state || q.Get("code") == "" {
		return 0, fmt.Errorf("invalid response: %s %s", q.Get("error"), q.Get("error_description"))
	}
	var created struct {
		Accounts []account `json:"accounts"`
	}
	if err := call("POST", "/sessions", nil, map[string]string{"code": q.Get("code")}, &created); err != nil {
		return 0, err
	}
	sessions, err := loadSessions()
	if err != nil {
		return 0, err
	}
	sessions[p.Bank] = session{ValidUntil: p.until, Accounts: created.Accounts}
	return len(created.Accounts), saveSessions(sessions)
}

func cmdLink(name, country string) error {
	pending, err := startLink(name, country)
	if err != nil {
		return err
	}
	fmt.Printf("\nOpen this address and approve the access with your bank:\n\n%s\n\n", pending.URL)
	fmt.Println("The final page may show a connection error, this is expected.")
	fmt.Print("Paste the full address of that page here: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return err
	}
	count, err := finishLink(pending, line)
	if err != nil {
		return err
	}
	fmt.Printf("%d account(s) authorized. Run \"sync\" now to fetch the full history.\n", count)
	return nil
}

// accountName identifies an account in the database. The uid changes with each
// authorization, the IBAN or hash stay.
func accountName(bankName string, acc account) string {
	id := acc.AccountID.IBAN
	if id == "" {
		id = acc.Hash
	}
	if id == "" {
		id = acc.UID
	}
	return fmt.Sprintf("%s %s %s", bankName, acc.Currency, id[max(0, len(id)-6):])
}

func openDB() (*sql.DB, error) {
	db, err := sql.Open("sqlite", filepath.Join(dataDir(), "banque.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS operations(
			account TEXT, key TEXT, date TEXT, amount REAL, currency TEXT,
			label TEXT, status TEXT, raw TEXT, PRIMARY KEY(account, key));
		CREATE TABLE IF NOT EXISTS balances(
			account TEXT, fetched TEXT, type TEXT, amount REAL, currency TEXT);
		CREATE INDEX IF NOT EXISTS balances_latest ON balances(account, fetched);
		CREATE TABLE IF NOT EXISTS aliases(account TEXT PRIMARY KEY, label TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS settings(name TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS api_keys(id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL, hash TEXT NOT NULL UNIQUE, created TEXT NOT NULL);
		-- old keys: reference only
		UPDATE OR IGNORE operations SET key = key || '|' || COALESCE(json_extract(raw,'$.credit_debit_indicator'),'')
			WHERE key = json_extract(raw,'$.entry_reference');`)
	return db, err
}

// toRow converts a transaction; seen tells apart duplicates without a reference.
func toRow(raw json.RawMessage, seen map[string]int) (row, error) {
	var t transaction
	if err := json.Unmarshal(raw, &t); err != nil {
		return row{}, err
	}
	amount, err := strconv.ParseFloat(t.Amount.Amount, 64)
	if err != nil {
		return row{}, fmt.Errorf("unreadable amount: %w", err)
	}
	amount = math.Abs(amount)
	other := t.Debtor
	if t.Indicator == "DBIT" {
		amount, other = -amount, t.Creditor
	}
	var parts []string
	if other != nil && other.Name != "" {
		parts = append(parts, other.Name)
	}
	parts = append(parts, t.Remittance...)
	r := row{
		key: t.Reference, amount: amount, currency: t.Amount.Currency,
		label: strings.Join(parts, " "), status: t.Status, raw: string(raw),
	}
	for _, d := range []string{t.BookingDate, t.ValueDate, t.TransactionDate} {
		if d != "" {
			r.date = d
			break
		}
	}
	if r.key != "" {
		// N26 gives the same reference to the debit and the credit of one movement.
		r.key += "|" + t.Indicator
		seen[r.key]++
		if n := seen[r.key]; n > 1 {
			r.key += "|" + strconv.Itoa(n)
		}
	} else {
		base := fmt.Sprintf("%s|%.2f|%s|%s", r.date, r.amount, r.label, r.status)
		seen[base]++
		sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d", base, seen[base]))
		r.key = hex.EncodeToString(sum[:])
	}
	return r, nil
}

func fetchRows(uid string, full bool, psu http.Header) ([]row, error) {
	query := url.Values{}
	if full {
		query.Set("strategy", "longest")
	} else {
		query.Set("date_from", time.Now().AddDate(0, 0, -30).Format(time.DateOnly))
	}
	var rows []row
	seen := map[string]int{}
	for {
		var page struct {
			Transactions []json.RawMessage `json:"transactions"`
			Next         string            `json:"continuation_key"`
		}
		if err := callAs(psu, "GET", "/accounts/"+url.PathEscape(uid)+"/transactions", query, nil, &page); err != nil {
			return nil, err
		}
		for _, raw := range page.Transactions {
			r, err := toRow(raw, seen)
			if err != nil {
				return nil, err
			}
			rows = append(rows, r)
		}
		if page.Next == "" {
			return rows, nil
		}
		query.Set("continuation_key", page.Next)
	}
}

func syncAccount(db *sql.DB, name string, acc account, full bool, psu http.Header) error {
	var balances struct {
		Balances []struct {
			Amount money  `json:"balance_amount"`
			Type   string `json:"balance_type"`
		} `json:"balances"`
	}
	if err := callAs(psu, "GET", "/accounts/"+url.PathEscape(acc.UID)+"/balances", nil, nil, &balances); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	for _, b := range balances.Balances {
		if _, err := db.Exec("INSERT INTO balances VALUES(?,?,?,?,?)",
			name, now, b.Type, b.Amount.Amount, b.Amount.Currency); err != nil {
			return err
		}
		fmt.Printf("%s: %s %s (%s)\n", name, b.Amount.Amount, b.Amount.Currency, b.Type)
	}

	var known int
	if err := db.QueryRow("SELECT COUNT(*) FROM operations WHERE account=?", name).Scan(&known); err != nil {
		return err
	}
	rows, err := fetchRows(acc.UID, full || known == 0, psu)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Pending transactions change or disappear: replace them.
	if _, err := tx.Exec("DELETE FROM operations WHERE account=? AND status!='BOOK'", name); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.Exec("INSERT OR REPLACE INTO operations VALUES(?,?,?,?,?,?,?,?)",
			name, r.key, r.date, r.amount, r.currency, r.label, r.status, r.raw); err != nil {
			return err
		}
	}
	fmt.Printf("  %d transaction(s) read\n", len(rows))
	return tx.Commit()
}

// cmdSync takes psu headers only when the user asked for this sync.
func cmdSync(full bool, psu http.Header) error {
	sessions, err := loadSessions()
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		return errors.New("no authorized bank: start with \"link\"")
	}
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := setSetting(db, "synced_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	failed, limited := false, false
	for bankName, s := range sessions {
		for _, acc := range s.Accounts {
			name := accountName(bankName, acc)
			if err := syncAccount(db, name, acc, full, psu); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
				failed = true
				limited = limited || strings.Contains(err.Error(), "ASPSP_RATE_LIMIT_EXCEEDED")
			}
		}
	}
	if limited {
		return errors.New("incomplete sync: the bank's access limit is reached, try again in a few hours")
	}
	if failed {
		return errors.New("incomplete sync")
	}
	return nil
}

func cmdExport() error {
	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query("SELECT account, key, date, amount, currency, label, status FROM operations ORDER BY date DESC")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	f, err := os.Create(filepath.Join(dataDir(), "operations.csv"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"id", "account", "date", "amount", "currency", "label", "status"})
	for rows.Next() {
		var acc, key, date, currency, label, status sql.NullString
		var amount float64
		if err := rows.Scan(&acc, &key, &date, &amount, &currency, &label, &status); err != nil {
			return err
		}
		_ = w.Write([]string{operationID(operation{account: acc.String, key: key.String}), acc.String, date.String, strconv.FormatFloat(amount, 'f', 2, 64),
			currency.String, label.String, status.String})
	}
	w.Flush()
	if err := errors.Join(rows.Err(), w.Error()); err != nil {
		return err
	}
	fmt.Println(filepath.Join(dataDir(), "operations.csv"), "written")
	return nil
}

func run(args []string) error {
	arg := func(i int, fallback string) string {
		if i < len(args) {
			return args[i]
		}
		return fallback
	}
	switch arg(0, "") {
	case "banks":
		name, country := arg(1, ""), arg(2, "FR")
		// "banks FR": a lone country code is not a bank name.
		if len(args) == 2 && len(name) == 2 && name == strings.ToUpper(name) {
			name, country = "", name
		}
		return cmdBanks(name, country)
	case "link":
		if len(args) < 2 {
			return errUsage
		}
		return cmdLink(args[1], arg(2, "FR"))
	case "sync":
		return cmdSync(arg(1, "") == "full", nil)
	case "export":
		return cmdExport()
	case "key":
		if len(args) < 2 {
			return errUsage
		}
		return cmdKey(args[1])
	case "web":
		return cmdWeb(arg(1, ""))
	case "serve":
		return cmdServe()
	case "tui":
		return cmdTUI()
	}
	return errUsage
}

func main() {
	syscall.Umask(0o077) // banque.db and operations.csv readable by you only
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
