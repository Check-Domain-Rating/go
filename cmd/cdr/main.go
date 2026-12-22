package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	cdr "github.com/Check-Domain-Rating/go"
)

func main() {
	apiKey := flag.String("api-key", os.Getenv("CHECKDOMAINRATING_API_KEY"), "CheckDomainRating.com API key (or set CHECKDOMAINRATING_API_KEY)")
	asJSON := flag.Bool("json", false, "output raw JSON")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("cdr", cdr.Version)
		return
	}

	var domains []string
	domains = append(domains, flag.Args()...)

	stat, _ := os.Stdin.Stat()
	if (stat.Mode() & os.ModeCharDevice) == 0 {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error reading stdin: %v\n", err)
			os.Exit(1)
		}
		domains = append(domains, cdr.SplitDomains(string(data))...)
	}

	if len(domains) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: cdr [--json] [--api-key KEY] <domain> [domain...]")
		fmt.Fprintln(os.Stderr, "Or pipe domains on stdin: cat domains.txt | cdr")
		os.Exit(2)
	}

	client, err := cdr.NewClient(*apiKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	res, err := client.Rate(context.Background(), domains)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	for _, row := range res.Ratings {
		name := row.Input
		if row.Domain != nil && *row.Domain != "" {
			name = *row.Domain
		}
		val := "none"
		if row.Rating != nil {
			val = fmt.Sprintf("%d", *row.Rating)
		}
		fmt.Printf("%s\t%s\n", strings.TrimSpace(name), val)
	}
}
