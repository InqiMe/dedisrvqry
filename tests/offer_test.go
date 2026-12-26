package tests

import (
	"testing"

	"github.com/InqiMe/dedisrvqry/internal/offer"
)

func TestParseEuros(t *testing.T) {
	cases := []struct {
		text    string
		want    int64
		wantErr bool
	}{
		{text: "63.30", want: 6330},
		{text: "1287.40", want: 128740},
		{text: "85", want: 8500},
		{text: "49.0", want: 4900},
		{text: "1.7", want: 170},
		{text: "0.0461", want: 5}, // An hourly price of 4.61 cents rounds up.
		{text: "0.125", want: 13},
		{text: "0.1249", want: 12},
		{text: "0.995", want: 100}, // The half-up carry runs from 99 cents into the next euro.
		{text: " 85 ", want: 8500},
		{text: "85.", wantErr: true},
		{text: "", wantErr: true},
		{text: "-5", wantErr: true},
		{text: "1,70", wantErr: true},
		{text: "from 83.00", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			got, err := offer.ParseEuros(c.text)
			if c.wantErr {
				if err == nil {
					t.Fatalf("ParseEuros(%q) = %+v, want an error", c.text, got)
				}
				return
			}
			if err != nil || got != (offer.Money{AmountMinor: c.want, Currency: offer.EUR}) {
				t.Fatalf("ParseEuros(%q) = %+v, %v; want %d cents", c.text, got, err, c.want)
			}
		})
	}
}

func TestParseSizeGB(t *testing.T) {
	cases := []struct {
		value, unit string
		want        int
		wantErr     bool
	}{
		{value: "1.92", unit: "TB", want: 1920},
		{value: "22", unit: "TB", want: 22000},
		{value: "4.0", unit: "TB", want: 4000},
		{value: "512", unit: "GB", want: 512},
		{value: "250", unit: "gb", want: 250},
		{value: "0.5", unit: "GB", want: 1},
		{value: "0.995", unit: "GB", want: 1},
		{value: "0.995", unit: "TB", want: 995},
		{value: " 512 ", unit: " gb ", want: 512},
		{value: "0", unit: "GB", wantErr: true},
		{value: "0.499", unit: "GB", wantErr: true}, // It rounds to 0, and no disk has that size.
		{value: "0", unit: "TB", wantErr: true},
		{value: "85.", unit: "GB", wantErr: true},
		{value: "1.5", unit: "PB", wantErr: true},
		{value: "x", unit: "GB", wantErr: true},
		{value: "1.2345", unit: "TB", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.value+" "+c.unit, func(t *testing.T) {
			got, err := offer.ParseSizeGB(c.value, c.unit)
			if c.wantErr {
				if err == nil {
					t.Fatalf("ParseSizeGB(%q, %q) = %d, want an error", c.value, c.unit, got)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("ParseSizeGB(%q, %q) = %d, %v; want %d", c.value, c.unit, got, err, c.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	valid := offer.Offer{
		ID:       "9000101",
		CPU:      offer.CPU{Name: "Intel Core i7-6700"},
		RAMGB:    24,
		Location: offer.Location{Country: "DE", Site: "FSN9-DC91"},
		Price:    offer.Money{AmountMinor: 6330, Currency: offer.EUR},
	}
	cases := []struct {
		name    string
		change  func(*offer.Offer)
		wantErr bool
	}{
		{"valid", func(*offer.Offer) {}, false},
		{"no ID", func(o *offer.Offer) { o.ID = "" }, true},
		{"no CPU name", func(o *offer.Offer) { o.CPU.Name = "" }, true},
		{"no RAM", func(o *offer.Offer) { o.RAMGB = 0 }, true},
		{"no price", func(o *offer.Offer) { o.Price = offer.Money{} }, true},
		{"price in another currency", func(o *offer.Offer) { o.Price.Currency = "USD" }, true},
		{"setup fee in another currency", func(o *offer.Offer) { o.SetupFee = &offer.Money{AmountMinor: 100, Currency: "USD"} }, true},
		{"negative setup fee", func(o *offer.Offer) { o.SetupFee = &offer.Money{AmountMinor: -1, Currency: offer.EUR} }, true},
		{"stated zero setup fee", func(o *offer.Offer) { o.SetupFee = &offer.Money{Currency: offer.EUR} }, false},
		{"country written out", func(o *offer.Offer) { o.Location.Country = "Germany" }, true},
		{"country in lower case", func(o *offer.Offer) { o.Location.Country = "de" }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := valid
			c.change(&o)
			if err := o.Validate(); (err != nil) != c.wantErr {
				t.Fatalf("Validate() = %v, want an error: %v", err, c.wantErr)
			}
		})
	}
}

func TestAnyValid(t *testing.T) {
	valid := offer.Offer{
		ID:       "a",
		CPU:      offer.CPU{Name: "cpu"},
		RAMGB:    8,
		Price:    offer.Money{AmountMinor: 100, Currency: offer.EUR},
		Location: offer.Location{Country: "DE"},
	}
	invalid := offer.Offer{ID: "b"}
	cases := []struct {
		name   string
		offers []offer.Offer
		want   bool
	}{
		{name: "empty", want: false},
		{name: "one valid", offers: []offer.Offer{invalid, valid}, want: true},
		{name: "all invalid", offers: []offer.Offer{invalid, invalid}, want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := offer.AnyValid(c.offers); got != c.want {
				t.Errorf("AnyValid = %v, want %v", got, c.want)
			}
		})
	}
}
