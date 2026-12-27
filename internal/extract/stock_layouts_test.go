package extract

import "testing"

// Every mix of these layouts must leave the stock open or get it right.
func TestStockLayoutsNeverMislead(t *testing.T) {
	prices := []string{`<p>USD 899.00</p>`, `<div>899.00 USD</div>`, `<p>USD 899.00 <a href="/shipping">Shipping policy</a></p>`}
	stocks := map[string][]string{
		"InStock": {
			`<p>In stock</p>`, `<div>In stock</div>`, `<p>In stock, ships today</p>`, `<p>In stock <a href="/d">Delivery</a></p>`,
			`<table><tr><th>Availability</th><td>In stock</td></tr></table>`, `<dl><dt>Availability</dt><dd>In stock</dd></dl>`,
			`<p>In stock<span class="eta">ships today</span></p>`, `<div><div>12</div><div>in stock</div></div>`, `<dl><dt>In stock</dt><dd>Yes</dd></dl>`, `<p>In stock</p><div>0</div>`, `<p>In stock, no minimum order</p>`,
		},
		"OutOfStock": {
			`<p>Out of stock</p>`, `<p>Sold out</p>`, `<p>Out of stock</p><p>Notify me when back in stock</p>`, `<p>Back in stock in May</p>`,
			`<p>Currently not<span>in stock</span></p>`, `<p>Out of<b>stock</b></p>`, `<div><div>In stock</div><div>0</div></div>`, `<p>In stock:</p><p>0</p>`, `<div><div>0</div><div>in stock</div></div>`, `<div><div>0 units</div><div>in stock</div></div>`,
			`<div><div>In stock:</div><div>0 units</div></div>`, `<div><div>In stock</div><div>No</div></div>`, `<dl><dt>In stock</dt><dd>No</dd></dl>`,
			`<table><tr><th>In stock</th><td>No</td></tr></table>`, `<table><tr><th>Item</th><th>In stock</th></tr><tr><td>Kayak</td><td>No</td></tr></table>`,
		},
	}
	extras := []string{
		``, `<p>Standard shipping: USD 25.00</p>`, `<div>0</div>`, `<p>When will it be back in stock?</p>`,
		`<aside><a href="/paddle">Paddle</a> <span>USD 149.00</span> <span>Out of stock</span></aside>`,
		`<aside><a href="/paddle">Paddle</a> <span>USD 149.00</span> <span>In stock</span></aside>`,
		`<aside><a href="/paddle"><div>Paddle</div><div>USD 149.00</div><div>Out of stock</div></a></aside>`,
		`<h2>You may also like</h2><div><a href="/paddle">Paddle</a> USD 149.00 Out of stock</div>`,
	}
	clear := 0
	for truth, layouts := range stocks {
		for _, stock := range layouts {
			for _, price := range prices {
				for _, extra := range extras {
					for _, body := range []string{price + stock + extra, stock + price + extra} {
						for _, state := range []string{"InStock", "OutOfStock"} {
							p := entityFixture(t, []string{`{"@context":"https://schema.org","@type":"Product","name":"Kayak","offers":{"@type":"Offer","price":"899.00","priceCurrency":"USD","availability":"https://schema.org/` + state + `"}}`}, "<h1>Kayak</h1>"+body)
							for _, n := range p.Nodes {
								for _, f := range n.Fields {
									if f.Name == "price" && f.State != "matched" {
										t.Fatal("price", f.State, body)
									}
									if f.Name != "availability" || f.State == "unverified" {
										continue
									}
									clear++
									if (f.State == "matched") != (state == truth) {
										t.Fatal(state, f.State, body)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if clear < 200 {
		t.Error("too few clear answers", clear)
	}
}
