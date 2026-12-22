# CheckDomainRating.com Go client and CLI

Look up the 0 to 100 rating of any domain in Go, or from your terminal with the `cdr` command.

The rating is an independent 0 to 100 logarithmic rating based on the number and authority of unique linking domains, computed from our own web-scale link index, refreshed monthly.

## Get a free API key

Create a free API key at https://checkdomainrating.com/account. It starts with `cdr_`.

A free key makes 25 requests per UTC day, with up to 100 domains in each request (2,500 domains a day). Paid plans lift the daily limit. See https://checkdomainrating.com/data for details.

## Install the Go package

```sh
go get github.com/Check-Domain-Rating/go@latest
```

## Usage

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	cdr "github.com/Check-Domain-Rating/go"
)

func main() {
	client, err := cdr.NewClient(os.Getenv("CHECKDOMAINRATING_API_KEY"))
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.Rate(context.Background(), []string{
		"example.com",
		"https://www.example.org/page",
	})
	if err != nil {
		log.Fatal(err)
	}

	for _, row := range result.Ratings {
		if row.Rating != nil {
			fmt.Printf("%s => %d\n", row.Input, *row.Rating)
		}
	}
}
```

Lists longer than 100 domains are split into batches of 100 automatically. Transient rate-limit and 5xx responses are retried for you.

## Install the CLI

With Go:

```sh
go install github.com/Check-Domain-Rating/go/cmd/cdr@latest
```

Or with Homebrew:

```sh
brew tap Check-Domain-Rating/tap
brew install cdr
```

Then run:

```sh
export CHECKDOMAINRATING_API_KEY=cdr_your_key
cdr example.com example.org
cat domains.txt | cdr --json
```

## Licence

MIT. See [LICENSE](LICENSE).
