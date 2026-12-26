package tests

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/auction"
	"github.com/InqiMe/dedisrvqry/internal/source/hetzner/dedicated"
)

// web is a transport that stands in for Hetzner and Wikipedia, and counts what they are asked.
type web struct {
	t *testing.T
	// names are the processors in Hetzner's auction that the table may lack.
	names []string
	// auctionStatus is the status of the auction's answer, and 0 stands for 200.
	auctionStatus int
	// withoutPrices says that the regular line-up writes its prices in a way that nobody knows.
	withoutPrices bool
	// inLineUp is a further processor in the regular line-up, with its counts, such as "Intel Core i7-6700 (4 cores)".
	inLineUp string
	// page returns Wikipedia's answer for a title.
	page func(title string) (status int, document []byte)

	hetznerRequests int
	asked           []string // The titles that Wikipedia was asked for, in order.
	log             strings.Builder
}

func (w *web) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := http.StatusNotFound, []byte(nil)
	switch req.URL.Host {
	case "www.hetzner.com":
		w.hetznerRequests++
		switch {
		case req.URL.String() == dedicated.URL && w.withoutPrices:
			status, body = http.StatusOK, []byte(strings.ReplaceAll(lineUp, "40.00", "forty"))
		case req.URL.String() == dedicated.URL && w.inLineUp != "":
			header, row, _ := strings.Cut(lineUp, "| [")
			status = http.StatusOK
			body = []byte(header + "| [" + row + "| [" + strings.Replace(row, "AMD EPYC 7313 (16 cores / 32 threads)", w.inLineUp, 1))
		case req.URL.String() == dedicated.URL:
			status, body = http.StatusOK, []byte(lineUp)
		case req.URL.String() == auction.JSONURL && w.auctionStatus != 0:
			status = w.auctionStatus
		case req.URL.String() == auction.JSONURL:
			status, body = http.StatusOK, auctionList(w.names)
		}
	case "en.wikipedia.org":
		// Wikimedia asks a bot for its name and a way to reach its operator, and refuses one that doesn't say so.
		if agent := req.Header.Get("User-Agent"); agent != "dedisrvqry-cpu-table-bot (https://github.com/InqiMe/dedisrvqry)" {
			w.t.Errorf("Wikipedia was asked under the User-Agent %q", agent)
		}
		title, found := strings.CutPrefix(req.URL.Path, "/api/rest_v1/page/html/")
		if !found {
			w.t.Errorf("Wikipedia was asked for %s", req.URL)
		}
		title = strings.ReplaceAll(title, "_", " ")
		w.asked = append(w.asked, title)
		status, body = w.page(title)
	default:
		w.t.Errorf("the job asked %s", req.URL)
	}
	header := http.Header{}
	if status == http.StatusTemporaryRedirect {
		header.Set("Location", "/api/rest_v1/page/html/Another_page")
	}
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}, nil
}

// lineUp is Hetzner's regular line-up in its form, with one processor that every table in these tests has.
const lineUp = `| Server | CPU | RAM | Storage | Locations | EUR/month | Setup fee EUR / USD |
|---|---|---|---|---|---:|---:|
| [MA11](https://example.test/) | AMD EPYC 7313 (16 cores / 32 threads) | 64 GB DDR4 | 2x 512 GB NVMe | Germany | 40.00 | 0.00 / 0.00 |
`

// auctionList writes Hetzner's auction with a server for each processor. Before them stand a processor that every table
// in these tests has, and one of an offer without RAM, which is invalid and must not be looked at.
func auctionList(names []string) []byte {
	var b strings.Builder
	b.WriteString(`{"server":[`)
	for i, name := range slices.Concat([]string{"Intel Celeron G1840", "AMD EPYC 7313"}, names) {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"Id":%d,"Hardware":{"CPU":{"Name":%q},"RAM":{"Size":%d,"SizeUnit":"GB"}},`+
			`"Prices":{"monthly":{"EUR":40}},"IPPrices":{"monthly":{"EUR":2},"Amount":1},`+
			`"Details":{"Datacenter":{"Name":"FSN9-DC91"}}}`, i+1, name, min(i, 1)*64)
	}
	b.WriteString(`]}`)
	return []byte(b.String())
}

// madeUpPage is what a made-up Wikipedia answers for the title of a mapped page. The zero value stands for a page that
// was edited a month ago, fits its mapping and has no rows.
type madeUpPage struct {
	status int           // 0 stands for 200.
	age    time.Duration // The time since the last edit, and 0 stands for a month.
	// changed says that the page calls the column with the models something else.
	changed bool
	// rows are the cells of the rows below each heading, in the order of the mapping's columns.
	rows map[string][][]string
}

// answer writes the page as Wikipedia does, with the headings and columns of its mapping. A column header has a single
// row here, so it can't write the mapped pages that have two.
func (p madeUpPage) answer(t *testing.T, title string) (int, []byte) {
	if p.status != 0 {
		return p.status, nil
	}
	if p.age == 0 {
		p.age = 30 * day
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<!DOCTYPE html><html about="//en.wikipedia.org/wiki/Special:Redirect/revision/%d"><head>`+
		`<meta property="dc:modified" content="%s"/><meta property="mw:htmlVersion" content="2.8.0"/>`+
		`<link rel="dc:isVersionOf" href="//en.wikipedia.org/wiki/%s"/></head><body>`,
		revision, today.Add(-p.age).Format(time.RFC3339), url.PathEscape(strings.ReplaceAll(title, " ", "_")))
	for i, table := range mappingOf(t, title).Tables {
		heading := strings.Join(table.Headings, " / ")
		columns := slices.Concat(table.Model, table.Cores)
		if table.Date != nil {
			columns = append(columns, *table.Date)
		}
		fmt.Fprintf(&b, `<section data-mw-section-id="%d"><h2>%s</h2><table><tbody><tr>`, i+1, html.EscapeString(heading))
		for j, column := range columns {
			label := column.Header[0]
			if j == 0 && p.changed {
				label = "Name"
			}
			fmt.Fprintf(&b, `<th>%s</th>`, html.EscapeString(label))
		}
		b.WriteString(`</tr>`)
		for _, cells := range p.rows[heading] {
			b.WriteString(`<tr>`)
			for _, cell := range cells {
				fmt.Fprintf(&b, `<td>%s</td>`, html.EscapeString(cell))
			}
			b.WriteString(`</tr>`)
		}
		b.WriteString(`</tbody></table></section>`)
	}
	b.WriteString(`</body></html>`)
	return http.StatusOK, b.Bytes()
}
