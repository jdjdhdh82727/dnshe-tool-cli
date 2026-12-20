package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	version = "1.0.0"
	baseURL = "https://api005.dnshe.com/index.php?m=domain_hub"
)

type Config struct {
	APIKey     string `json:"apiKey,omitempty"`
	APISecret  string `json:"apiSecret,omitempty"`
	DDNSToken  string `json:"ddnsToken,omitempty"`
}

type APIOptions struct {
	Method  string
	Params  map[string]string
	Body    any
	Auth    bool
	Headers map[string]string
}

var stdinReader = bufio.NewReader(os.Stdin)

func configPaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(home, ".config", "dnshe-tool")
	return dir, filepath.Join(dir, "config.json"), nil
}

func loadConfig() Config {
	_, file, err := configPaths()
	if err != nil {
		return Config{}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return Config{}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}
	}
	return cfg
}

func saveConfig(cfg Config) error {
	dir, file, err := configPaths()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(file, 0o600)
}

func prompt(question string) (string, error) {
	fmt.Print(question)
	line, err := stdinReader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func credentials() (map[string]string, error) {
	cfg := loadConfig()
	apiKey := firstNonEmpty(os.Getenv("DNSHE_API_KEY"), cfg.APIKey)
	apiSecret := firstNonEmpty(os.Getenv("DNSHE_API_SECRET"), cfg.APISecret)

	if apiKey == "" || apiSecret == "" {
		return nil, errors.New("Not logged in. Run: dnshe-tool auth login")
	}

	return map[string]string{
		"X-API-Key":    apiKey,
		"X-API-Secret": apiSecret,
	}, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func parseData(raw string) (any, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, errors.New("--data must contain valid JSON")
	}
	return out, nil
}

func callAPI(endpoint, action string, opts APIOptions) (any, error) {
	method := opts.Method
	if method == "" {
		method = http.MethodGet
	}

	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}

	q := u.Query()
	q.Set("endpoint", endpoint)
	if action != "" {
		q.Set("action", action)
	}
	for k, v := range opts.Params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()

	headers := make(map[string]string)
	for k, v := range opts.Headers {
		headers[k] = v
	}

	if opts.Auth {
		creds, err := credentials()
		if err != nil {
			return nil, err
		}
		for k, v := range creds {
			headers[k] = v
		}
	} else if creds, err := credentials(); err == nil {
		for k, v := range creds {
			if _, exists := headers[k]; !exists {
				headers[k] = v
			}
		}
	}

	var bodyReader io.Reader
	if opts.Body != nil {
		encoded, err := json.Marshal(opts.Body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encoded)
		headers["Content-Type"] = "application/json"
	}

	req, err := http.NewRequest(method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	text := string(respBytes)

	var parsed any
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		parsed = text
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, text)
	}

	switch v := parsed.(type) {
	case string:
		fmt.Println(v)
	default:
		pretty, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			fmt.Println(text)
		} else {
			fmt.Println(string(pretty))
		}
	}

	return parsed, nil
}

func confirmAction(question string, skip bool) (bool, error) {
	if skip {
		return true, nil
	}
	ans, err := prompt(question)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(ans, "yes"), nil
}

func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "dnshe-tool",
		Short:         "DNSHE Domain Hub API CLI",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.SetVersionTemplate("{{.Version}}\n")
	if vf := rootCmd.Flags().Lookup("version"); vf != nil {
		vf.Shorthand = "v"
		vf.Hidden = true
	}

	// AUTH
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Authentication",
	}

	authLoginCmd := &cobra.Command{
		Use:   "login",
		Short: "Login and save DNSHE API credentials",
		RunE: func(cmd *cobra.Command, args []string) error {
			apiKey := os.Getenv("DNSHE_API_KEY")
			if apiKey == "" {
				var err error
				apiKey, err = prompt("DNSHE API Key: ")
				if err != nil {
					return err
				}
			}

			apiSecret := os.Getenv("DNSHE_API_SECRET")
			if apiSecret == "" {
				var err error
				apiSecret, err = prompt("DNSHE API Secret: ")
				if err != nil {
					return err
				}
			}

			ddnsToken := os.Getenv("DNSHE_DDNS_TOKEN")
			if ddnsToken == "" {
				var err error
				ddnsToken, err = prompt("DNSHE DDNS Token (optional): ")
				if err != nil {
					return err
				}
			}

			if apiKey == "" || apiSecret == "" {
				return errors.New("API key and secret are required.")
			}

			if err := saveConfig(Config{
				APIKey:    apiKey,
				APISecret: apiSecret,
				DDNSToken: ddnsToken,
			}); err != nil {
				return err
			}

			fmt.Println("DNSHE credentials saved.")
			return nil
		},
	}

	authStatusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show local authentication status",
		Run: func(cmd *cobra.Command, args []string) {
			cfg := loadConfig()
			fmt.Println("DNSHE Authentication")
			fmt.Println("API Key:", configuredLabel(firstNonEmpty(os.Getenv("DNSHE_API_KEY"), cfg.APIKey)))
			fmt.Println("API Secret:", configuredLabel(firstNonEmpty(os.Getenv("DNSHE_API_SECRET"), cfg.APISecret)))
			fmt.Println("DDNS Token:", configuredLabel(firstNonEmpty(os.Getenv("DNSHE_DDNS_TOKEN"), cfg.DDNSToken)))
		},
	}

	authLogoutCmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove saved credentials",
		Run: func(cmd *cobra.Command, args []string) {
			if _, file, err := configPaths(); err == nil {
				_ = os.Remove(file)
			}
			fmt.Println("Logged out. Saved credentials removed.")
		},
	}

	authCmd.AddCommand(authLoginCmd, authStatusCmd, authLogoutCmd)

	// DOMAINS
	domainsCmd := &cobra.Command{
		Use:   "domains",
		Short: "Manage subdomains",
	}

	var listSearch, listRootdomain, listStatus, listSortBy, listSortDir, listFields string
	var listPerPage, listCursorID int
	domainsListCmd := &cobra.Command{
		Use:   "list",
		Short: "List subdomains",
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]string{
				"search":     listSearch,
				"rootdomain": listRootdomain,
				"status":     listStatus,
				"sort_by":    listSortBy,
				"sort_dir":   listSortDir,
				"fields":     listFields,
			}
			if cmd.Flags().Changed("per-page") {
				params["per_page"] = strconv.Itoa(listPerPage)
			}
			if cmd.Flags().Changed("cursor-id") {
				params["cursor_id"] = strconv.Itoa(listCursorID)
			}
			_, err := callAPI("subdomains", "list", APIOptions{
				Auth:   true,
				Params: params,
			})
			return err
		},
	}
	domainsListCmd.Flags().StringVar(&listSearch, "search", "", "")
	domainsListCmd.Flags().StringVar(&listRootdomain, "rootdomain", "", "")
	domainsListCmd.Flags().StringVar(&listStatus, "status", "", "")
	domainsListCmd.Flags().StringVar(&listSortBy, "sort-by", "", "")
	domainsListCmd.Flags().StringVar(&listSortDir, "sort-dir", "", "")
	domainsListCmd.Flags().IntVar(&listPerPage, "per-page", 0, "")
	domainsListCmd.Flags().IntVar(&listCursorID, "cursor-id", 0, "")
	domainsListCmd.Flags().StringVar(&listFields, "fields", "", "")

	var createSubdomain, createDomain string
	domainsCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "Register a subdomain",
		RunE: func(cmd *cobra.Command, args []string) error {
			sub := createSubdomain
			if sub == "" {
				var err error
				sub, err = prompt("Subdomain: ")
				if err != nil {
					return err
				}
			}
			dom := createDomain
			if dom == "" {
				var err error
				dom, err = prompt("Root domain: ")
				if err != nil {
					return err
				}
			}
			_, err := callAPI("subdomains", "create", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body: map[string]any{
					"subdomain": sub,
					"domain":    dom,
				},
			})
			return err
		},
	}
	domainsCreateCmd.Flags().StringVar(&createSubdomain, "subdomain", "", "")
	domainsCreateCmd.Flags().StringVar(&createDomain, "domain", "", "")

	var domainID string
	domainsGetCmd := &cobra.Command{
		Use:   "get",
		Short: "Get subdomain details and DNS records",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("subdomains", "get", APIOptions{
				Auth:   true,
				Params: map[string]string{"subdomain_id": domainID},
			})
			return err
		},
	}
	domainsGetCmd.Flags().StringVar(&domainID, "id", "", "Subdomain ID")
	_ = domainsGetCmd.MarkFlagRequired("id")

	var renewID string
	domainsRenewCmd := &cobra.Command{
		Use:   "renew",
		Short: "Renew a subdomain",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("subdomains", "renew", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   map[string]any{"subdomain_id": renewID},
			})
			return err
		},
	}
	domainsRenewCmd.Flags().StringVar(&renewID, "id", "", "Subdomain ID")
	_ = domainsRenewCmd.MarkFlagRequired("id")

	var deleteDomainID string
	var deleteDomainYes bool
	domainsDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete a subdomain",
		RunE: func(cmd *cobra.Command, args []string) error {
			ok, err := confirmAction(fmt.Sprintf("Delete subdomain %s? (yes/no): ", deleteDomainID), deleteDomainYes)
			if err != nil || !ok {
				return err
			}
			_, err = callAPI("subdomains", "delete", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   map[string]any{"subdomain_id": deleteDomainID},
			})
			return err
		},
	}
	domainsDeleteCmd.Flags().StringVar(&deleteDomainID, "id", "", "Subdomain ID")
	domainsDeleteCmd.Flags().BoolVar(&deleteDomainYes, "yes", false, "Skip confirmation")
	_ = domainsDeleteCmd.MarkFlagRequired("id")

	domainsCmd.AddCommand(domainsListCmd, domainsCreateCmd, domainsGetCmd, domainsRenewCmd, domainsDeleteCmd)

	// DNS RECORDS
	dnsCmd := &cobra.Command{
		Use:   "dns",
		Short: "Manage DNS records",
	}

	var dnsListID string
	dnsListCmd := &cobra.Command{
		Use:   "list",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("dns_records", "list", APIOptions{
				Auth:   true,
				Params: map[string]string{"subdomain_id": dnsListID},
			})
			return err
		},
	}
	dnsListCmd.Flags().StringVar(&dnsListID, "id", "", "Subdomain ID")
	_ = dnsListCmd.MarkFlagRequired("id")

	var dnsCreateData string
	dnsCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "Create DNS record",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := parseData(dnsCreateData)
			if err != nil {
				return err
			}
			if body == nil {
				subID, err := prompt("Subdomain ID: ")
				if err != nil {
					return err
				}
				recType, err := prompt("Record type (A/AAAA/CNAME/MX/TXT/NS/SRV/CAA): ")
				if err != nil {
					return err
				}
				name, err := prompt("Record name (@ for root): ")
				if err != nil {
					return err
				}
				content, err := prompt("Record content: ")
				if err != nil {
					return err
				}
				body = map[string]any{
					"subdomain_id": subID,
					"type":         recType,
					"name":         name,
					"content":      content,
				}
			}
			_, err = callAPI("dns_records", "create", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   body,
			})
			return err
		},
	}
	dnsCreateCmd.Flags().StringVar(&dnsCreateData, "data", "", "JSON request body")

	var dnsUpdateData string
	dnsUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "Modify DNS record",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := parseData(dnsUpdateData)
			if err != nil {
				return err
			}
			if body == nil {
				id, err := prompt("Record ID: ")
				if err != nil {
					return err
				}
				recType, err := prompt("Record type: ")
				if err != nil {
					return err
				}
				content, err := prompt("Record content: ")
				if err != nil {
					return err
				}
				ttlRaw, err := prompt("TTL: ")
				if err != nil {
					return err
				}
				ttl := 600
				if ttlRaw != "" {
					if parsedTTL, err := strconv.Atoi(ttlRaw); err == nil {
						ttl = parsedTTL
					}
				}
				body = map[string]any{
					"id":      id,
					"type":    recType,
					"content": content,
					"ttl":     ttl,
				}
			}
			_, err = callAPI("dns_records", "modify", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   body,
			})
			return err
		},
	}
	dnsUpdateCmd.Flags().StringVar(&dnsUpdateData, "data", "", "JSON request body")

	var dnsDeleteID, dnsDeleteRecordID string
	var dnsDeleteYes bool
	dnsDeleteCmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete DNS record by ID or provider record ID",
		RunE: func(cmd *cobra.Command, args []string) error {
			var body map[string]any
			switch {
			case dnsDeleteID != "":
				body = map[string]any{"id": dnsDeleteID}
			case dnsDeleteRecordID != "":
				body = map[string]any{"record_id": dnsDeleteRecordID}
			default:
				return errors.New("Provide --id or --record-id")
			}

			ok, err := confirmAction("Delete this DNS record? (yes/no): ", dnsDeleteYes)
			if err != nil || !ok {
				return err
			}
			_, err = callAPI("dns_records", "delete", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   body,
			})
			return err
		},
	}
	dnsDeleteCmd.Flags().StringVar(&dnsDeleteID, "id", "", "")
	dnsDeleteCmd.Flags().StringVar(&dnsDeleteRecordID, "record-id", "", "")
	dnsDeleteCmd.Flags().BoolVar(&dnsDeleteYes, "yes", false, "")

	dnsCmd.AddCommand(dnsListCmd, dnsCreateCmd, dnsUpdateCmd, dnsDeleteCmd)

	// DDNS
	ddnsCmd := &cobra.Command{
		Use:   "ddns",
		Short: "Dynamic DNS",
	}

	var ddnsIP string
	ddnsUpdateCmd := &cobra.Command{
		Use:   "update",
		Short: "Update dynamic IP",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			token := firstNonEmpty(os.Getenv("DNSHE_DDNS_TOKEN"), cfg.DDNSToken)
			if token == "" {
				return errors.New("Missing DNSHE DDNS token.")
			}

			headers := map[string]string{}
			var body any
			if ddnsIP != "" {
				headers["X-DDNS-Token"] = token
				body = map[string]any{"ip": ddnsIP}
			} else {
				headers["Authorization"] = "Bearer " + token
			}

			_, err := callAPI("ddns", "update", APIOptions{
				Method:  http.MethodPost,
				Auth:    false,
				Headers: headers,
				Body:    body,
			})
			return err
		},
	}
	ddnsUpdateCmd.Flags().StringVar(&ddnsIP, "ip", "", "")
	ddnsCmd.AddCommand(ddnsUpdateCmd)

	// API KEYS
	keysCmd := &cobra.Command{
		Use:   "keys",
		Short: "Manage API keys",
	}

	keysListCmd := &cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("keys", "list", APIOptions{Auth: true})
			return err
		},
	}

	var keyName, keyWhitelist string
	keysCreateCmd := &cobra.Command{
		Use: "create",
		RunE: func(cmd *cobra.Command, args []string) error {
			name := keyName
			if name == "" {
				var err error
				name, err = prompt("Key name: ")
				if err != nil {
					return err
				}
			}
			_, err := callAPI("keys", "create", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body: map[string]any{
					"key_name":     name,
					"ip_whitelist": keyWhitelist,
				},
			})
			return err
		},
	}
	keysCreateCmd.Flags().StringVar(&keyName, "name", "", "")
	keysCreateCmd.Flags().StringVar(&keyWhitelist, "whitelist", "", "")

	keysCmd.AddCommand(keysListCmd, keysCreateCmd)

	for _, action := range []string{"regenerate", "delete"} {
		act := action
		var keyID string
		var keyYes bool
		c := &cobra.Command{
			Use: act,
			RunE: func(cmd *cobra.Command, args []string) error {
				if act == "delete" {
					ok, err := confirmAction("Delete API key? (yes/no): ", keyYes)
					if err != nil || !ok {
						return err
					}
				}
				_, err := callAPI("keys", act, APIOptions{
					Method: http.MethodPost,
					Auth:   true,
					Body:   map[string]any{"key_id": keyID},
				})
				return err
			},
		}
		c.Flags().StringVar(&keyID, "id", "", "Key ID")
		c.Flags().BoolVar(&keyYes, "yes", false, "")
		_ = c.MarkFlagRequired("id")
		keysCmd.AddCommand(c)
	}

	// DOMAIN GIFTS
	giftsCmd := &cobra.Command{
		Use:   "domain-gifts",
		Short: "Domain gifts",
	}

	giftsListCmd := &cobra.Command{
		Use: "list",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("gifts", "list", APIOptions{Auth: true})
			return err
		},
	}

	var giftInitiateID string
	giftsInitiateCmd := &cobra.Command{
		Use: "initiate",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("gifts", "initiate", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   map[string]any{"subdomain_id": giftInitiateID},
			})
			return err
		},
	}
	giftsInitiateCmd.Flags().StringVar(&giftInitiateID, "id", "", "Subdomain ID")
	_ = giftsInitiateCmd.MarkFlagRequired("id")

	var giftCode string
	giftsAcceptCmd := &cobra.Command{
		Use: "accept",
		RunE: func(cmd *cobra.Command, args []string) error {
			code := giftCode
			if code == "" {
				var err error
				code, err = prompt("Gift code: ")
				if err != nil {
					return err
				}
			}
			_, err := callAPI("gifts", "accept", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   map[string]any{"code": code},
			})
			return err
		},
	}
	giftsAcceptCmd.Flags().StringVar(&giftCode, "code", "", "")

	var giftCancelID string
	giftsCancelCmd := &cobra.Command{
		Use: "cancel",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("gifts", "cancel", APIOptions{
				Method: http.MethodPost,
				Auth:   true,
				Body:   map[string]any{"gift_id": giftCancelID},
			})
			return err
		},
	}
	giftsCancelCmd.Flags().StringVar(&giftCancelID, "id", "", "Gift ID")
	_ = giftsCancelCmd.MarkFlagRequired("id")

	giftsCmd.AddCommand(giftsListCmd, giftsInitiateCmd, giftsAcceptCmd, giftsCancelCmd)

	// QUOTA
	quotaCmd := &cobra.Command{
		Use:   "quota",
		Short: "Show account quota",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("quota", "", APIOptions{Auth: true})
			return err
		},
	}

	// WHOIS (NO LOGIN)
	var whoisDomain string
	whoisCmd := &cobra.Command{
		Use:   "whois",
		Short: "Look up domain WHOIS information",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := callAPI("whois", "", APIOptions{
				Auth:   true,
				Params: map[string]string{"domain": whoisDomain},
			})
			return err
		},
	}
	whoisCmd.Flags().StringVar(&whoisDomain, "domain", "", "Domain name")
	_ = whoisCmd.MarkFlagRequired("domain")

	rootCmd.AddCommand(authCmd, domainsCmd, dnsCmd, ddnsCmd, keysCmd, giftsCmd, quotaCmd, whoisCmd)
	return rootCmd
}

func configuredLabel(val string) string {
	if strings.TrimSpace(val) != "" {
		return "Configured"
	}
	return "Missing"
}

func main() {
	rootCmd := newRootCmd()
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "\nDNSHE Error:", err.Error())
		os.Exit(1)
	}
}
