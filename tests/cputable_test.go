package tests

import (
	"strings"
	"testing"

	"github.com/InqiMe/dedisrvqry/cpuwiki"
)

const cputableHeader = "key,vendor,family,model,year,cores_per_socket,threads_per_socket,source_page,revision\n"

func TestReadCPUTable(t *testing.T) {
	table := readCPUTable(t, "# A comment line before the header.\n"+cputableHeader+
		"core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n"+
		"# A comment between rows.\n"+
		"epyc-7402,amd,EPYC,EPYC 7402,2000,1,2,test page,2\n")
	want := cpuwiki.Entry{Key: "epyc-7402", Vendor: "amd", Family: "EPYC", Model: "EPYC 7402", Year: 2000,
		CoresPerSocket: 1, ThreadsPerSocket: 2, SourcePage: "test page", Revision: 2}
	if found := table.Match("AMD EPYC 7402").Entry; found == nil || *found != want {
		t.Errorf("the entry of the EPYC 7402 is %+v, want %+v", found, want)
	}
	if entries := table.Entries(); len(entries) != 2 || entries[0].Key != "core-i7-6700" {
		t.Errorf("Entries() = %+v, want the two rows in file order", entries)
	}
	changed := table.Entries()
	changed[0].Key = "changed"
	if found := table.Match("Intel Core i7-6700").Entry; found == nil || found.Key != "core-i7-6700" {
		t.Errorf("after changing a returned slice, the entry of the Core i7-6700 is %+v, want the original", found)
	}
	if entries := table.Entries(); entries[0].Key != "core-i7-6700" {
		t.Errorf("Entries() after changing a returned slice starts with %q, want the original", entries[0].Key)
	}
	table.Match("AMD EPYC 7402").Entry.Year = 1999
	if found := table.Match("AMD EPYC 7402").Entry; *found != want {
		t.Errorf("after changing a returned entry, the entry of the EPYC 7402 is %+v, want %+v", found, want)
	}
}

// TestReadLeavesOutUnusableRows guards a program that reads a newer table than it was built with. It has to lose the
// rows that it can't use, and no other. Each row here breaks one rule alone, and the rows around it are at the rules'
// limits.
func TestReadLeavesOutUnusableRows(t *testing.T) {
	const (
		before = "core-i7-6700,intel,Core i7,Core i7-6700,1995,1,1,test page,1\n"
		after  = "epyc-7402,amd,EPYC,EPYC 7402,2099,24,48,test page,2\n"
	)
	cases := []struct {
		name, row, wantReason string
	}{
		{"another vendor", "ryzen-5950x,arm,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1", `vendor "arm"`},
		{"no core", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,0,32,test page,1", "0 cores"},
		{"a negative number of cores", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,-1,32,test page,1", "-1 cores"},
		{"cores not a number", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,8+8,32,test page,1", `cores_per_socket "8+8"`},
		{"fewer threads than cores", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,15,test page,1", "15 threads"},
		{"a year too early", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,1994,16,32,test page,1", "year 1994"},
		{"a year too late", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2100,16,32,test page,1", "year 2100"},
		{"year not a number", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,soon,16,32,test page,1", `year "soon"`},
		{"no family", "ryzen-5950x,amd,,Ryzen 9 5950X,2020,16,32,test page,1", "family"},
		{"no page", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,,1", "page"},
		{"no revision", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,0", "revision 0"},
		{"a negative revision", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,-1", "revision -1"},
		{"revision not a number", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,latest", `revision "latest"`},
		{"a model of another key", "ryzen-5950x,amd,Ryzen 9,Ryzen 9 5900X,2020,16,32,test page,1", `"ryzen-5900x"`},
		{"a model without a family rule", "atom-n2800,intel,Atom,Atom N2800,2011,2,4,test page,1", "no family rule"},
		// The model gives no key either, so comparing the two isn't enough.
		{"no key", ",intel,Atom,Atom N2800,2011,2,4,test page,1", "no family rule"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			table, leftOut, err := cpuwiki.Read(strings.NewReader(cputableHeader + before + c.row + "\n" + after))
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if entries := table.Entries(); len(entries) != 2 ||
				entries[0].Key != "core-i7-6700" || entries[1].Key != "epyc-7402" {
				t.Errorf("Entries() = %+v, want the row before and the row after", entries)
			}
			if len(leftOut) != 1 || !strings.Contains(leftOut[0].Error(), c.wantReason) {
				t.Errorf("rows left out: %v; want one with a reason mentioning %q", leftOut, c.wantReason)
			}
		})
	}
}

// TestReadGivesEveryReason guards the number of rows left out and the first reason, which are all that a log shows of
// them. The keys are not in alphabetical order, so that sorted reasons would show.
func TestReadGivesEveryReason(t *testing.T) {
	_, leftOut, err := cpuwiki.Read(strings.NewReader(cputableHeader +
		"ryzen-5950x,arm,Ryzen 9,Ryzen 9 5950X,2020,16,32,test page,1\n" +
		"core-i7-6700,intel,Core i7,Core i7-6700,2015,4,8,test page,1\n" +
		"epyc-7402,amd,EPYC,EPYC 7402,soon,24,48,test page,1\n"))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(leftOut) != 2 || !strings.Contains(leftOut[0].Error(), `row "ryzen-5950x": vendor "arm"`) ||
		!strings.Contains(leftOut[1].Error(), `row "epyc-7402": year "soon"`) {
		t.Errorf("rows left out: %v; want the Ryzen for its vendor and then the EPYC for its year", leftOut)
	}
}

func TestReadCPUTableRefuses(t *testing.T) {
	const (
		usable   = "core-i7-6700,intel,Core i7,Core i7-6700,2000,1,2,test page,1\n"
		unusable = "core-i7-6700,intel,Core i7,Core i7-6700,soon,1,2,test page,1\n"
	)
	cases := []struct {
		name, csv, wantInError string
	}{
		{"wrong header", strings.Replace(cputableHeader, "model,year", "year,model", 1) + usable, "header"},
		{"repeated key", cputableHeader + usable + usable, "appears twice"},
		{"repeated key of an unusable row", cputableHeader + unusable + usable, "appears twice"},
		{"broken CSV", cputableHeader + usable + "epyc-7402,amd\n", "fields"},
		{"no row", cputableHeader, "no usable row"},
		{"no usable row", cputableHeader + unusable, `no usable row; the first of 1: row "core-i7-6700": year "soon"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			table, leftOut, err := cpuwiki.Read(strings.NewReader(c.csv))
			if err == nil || !strings.Contains(err.Error(), c.wantInError) {
				t.Fatalf("error = %v, want one mentioning %q", err, c.wantInError)
			}
			if table != nil || leftOut != nil {
				t.Errorf("beside the error, Read gave the table %+v and the reasons %v", table, leftOut)
			}
		})
	}
}
