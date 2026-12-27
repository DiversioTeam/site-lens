package extract

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/currency"

	"github.com/DiversioTeam/site-lens/internal/normalize"
	"github.com/DiversioTeam/site-lens/pkg/seo"
)

var (
	entityCurrency    = regexp.MustCompile(`^[A-Z]{3}$`)
	entityDecimal     = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
	entityPrice       = regexp.MustCompile(`\b([A-Z]{3})[\s$]*([0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?)\b|\b([0-9]+(?:,[0-9]{3})*(?:\.[0-9]+)?)\s*([A-Z]{3})\b`)
	entityVisibleDate = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)
)

type visibleBlock struct {
	p                                           seo.Passage
	words, context                              string
	price, currency, period, availability, date string
	basis                                       string
	qualified, mentionsStock, unclearPrice      bool
}

func billingBasis(words string) string {
	for _, basis := range []string{"employee", "seat", "learner", "license", "user", "organization", "account", "session", "team", "person"} {
		if strings.Contains(words, " per "+basis+" ") || words == " "+basis+" " {
			return basis
		}
	}
	return ""
}

func validCurrency(raw string) bool {
	if !entityCurrency.MatchString(raw) {
		return false
	}
	_, err := currency.ParseISO(raw)
	return err == nil
}

func entityWords(s string) string {
	return " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ") + " "
}

func period(words string) string {
	var found string
	for _, p := range []struct {
		value string
		forms []string
	}{
		{"monthly", []string{" monthly ", " month ", " p1m ", " mon ", " mo "}},
		{"annual", []string{" yearly ", " annually ", " year ", " annual ", " p1y ", " ann ", " yr "}},
		{"weekly", []string{" weekly ", " week ", " p1w "}},
	} {
		for _, s := range p.forms {
			if strings.Contains(words, s) {
				if found != "" && found != p.value {
					return ""
				}
				found = p.value
			}
		}
	}
	return found
}

var sentenceEnd = regexp.MustCompile(`[.!?;]\s+`)

// A question states nothing, and its answer can stand in the next element.
// Beside a link such as "Need help?" the stock is no part of the question.
var question = regexp.MustCompile(`[^.!?;]*\?["'”’)]*(\s|$)`)

// "In stock: no" is an answer. "In stock, no minimum order" is not.
var stockDenied = regexp.MustCompile(`(?i)\bin[ -]?stock["'”’)]*\s*[:?–—-]+["'”’)]*\s*no\b`)

// These match a whole element, such as <div>No</div> or <div>0 units</div>.
var (
	noAnswer = regexp.MustCompile(`(?i)^\s*(no|none|(0|zero)( [a-z]+){0,2}|false|not (?:available|in stock)|n/a|unavailable|[-–—✗✘×])[.!]?\s*$`)
	noCount  = regexp.MustCompile(`(?i)^\s*(no|none|not|(0|zero)( [a-z]+){0,2})\s*$`)
)

// answeredNo reports that the visible element before or after passage i can be
// a denial. A zero can also belong to an empty cart. Then a person decides.
func answeredNo(items []seo.Passage, i int) bool {
	seen := func(p seo.Passage) bool { return !p.Excluded && !p.Hidden && p.Text != "" }
	if next := slices.IndexFunc(items[i+1:], seen); next >= 0 && noAnswer.MatchString(items[i+1+next].Text) {
		return true
	}
	for i--; i >= 0; i-- {
		if seen(items[i]) {
			return noCount.MatchString(items[i].Text)
		}
	}
	return false
}

var stockStates = []string{"in stock", "out of stock", "sold out", "pre order", "discontinued", "limited availability", "back order"}

func mentionsStock(words string) bool {
	return slices.ContainsFunc(stockStates, func(state string) bool {
		return strings.Contains(words, " "+state+" ") || strings.Contains(words, " "+strings.ReplaceAll(state, " ", "")+" ")
	})
}

// sameStock knows two names for one state.
func sameStock(a, b string) bool {
	gone := []string{"out of stock", "sold out"}
	return a == b || slices.Contains(gone, a) && slices.Contains(gone, b)
}

// stockAgrees reports that everything the page says about the stock of this
// subject is clear and names one state. A label, a question, a table or a
// related product below the same heading leaves the answer to a person.
func stockAgrees(blocks []visibleBlock, anchor, locale string) bool {
	state := ""
	for _, b := range blocks {
		if !b.mentionsStock || !sameLanguage(b.p.Locale, locale) || !strings.Contains(b.context, anchor) {
			continue
		}
		if b.availability == "" || state != "" && !sameStock(state, b.availability) {
			return false
		}
		state = b.availability
	}
	return true
}

func dropStockQuestion(text string) string {
	asked := strings.TrimSpace(entityWords(text))
	verb, _, _ := strings.Cut(asked, " ")
	for _, now := range []string{" today", " now", " again", " yet"} {
		asked = strings.TrimSuffix(asked, now)
	}
	if slices.Contains([]string{"", "is", "are", "do", "does", "when", "will", "can"}, verb) || strings.HasSuffix(asked, "stock") || strings.HasSuffix(asked, "sold out") {
		return " "
	}
	return text
}

// stock returns "" for a sentence that denies a state, sets a condition for it
// or names two of them.
func stock(text string) string {
	if stockDenied.MatchString(text) {
		return ""
	}
	words := ""
	for _, sentence := range sentenceEnd.Split(question.ReplaceAllStringFunc(text, dropStockQuestion), -1) {
		words += entityWords(sentence) + "|" // No word reaches into the next sentence.
	}
	found := ""
	for _, v := range stockStates {
		for _, form := range []string{v, strings.ReplaceAll(v, " ", "")} {
			for rest := words; ; {
				before, after, ok := strings.Cut(rest, " "+form+" ")
				if !ok {
					break
				}
				rest = " " + after
				near := strings.Fields(before[strings.LastIndex(before, "|")+1:])
				// "Notify me when this item is back in stock" can be long.
				if slices.ContainsFunc(near, func(w string) bool {
					return slices.Contains([]string{"notify", "when", "once", "if", "until", "unless"}, w)
				}) {
					return ""
				}
				near = near[max(0, len(near)-4):]
				for i, word := range near {
					switch word {
					case "not", "no", "never", "cannot", "without", "0", "zero", "were", "was":
						return ""
					case "will": // It will be in stock, but not "We will ship today, in stock".
						if i+1 < len(near) && near[i+1] == "be" {
							return ""
						}
					case "t": // isn't and can't, but not T-shirt
						if i > 0 && strings.HasSuffix(near[i-1], "n") {
							return ""
						}
					}
				}
				// As in "In stock: 0" and "In stock soon". "Back in stock" is good
				// news. "Back in stock in May" and "back in stock alerts" are not.
				if next := append(strings.Fields(after), "|"); slices.Contains([]string{"0", "soon", "false", "tomorrow"}, next[0]) ||
					next[0] == "no" && strings.HasPrefix(next[1], "|") ||
					len(near) > 0 && near[len(near)-1] == "back" && !slices.Contains([]string{"|", "now", "today", "add", "buy"}, next[0]) {
					return ""
				}
				if found != "" && !sameStock(found, v) {
					return ""
				}
				found = v
			}
		}
	}
	return found
}

// Part of a number can stand in an element of its own, as in 8 .99. An amount
// with two decimals is complete, so "USD 12.00 2 left" keeps its price.
var (
	digitAfter  = regexp.MustCompile(`^\s*[.,]?\s*[0-9]`)
	cutDecimal  = regexp.MustCompile(`^[A-Z]{3}[\s$]*[0-9,]+\.[0-9]\s+[0-9]`)
	digitBefore = regexp.MustCompile(`[0-9]\s*[.,]?\s*$`)
)

// Money in the rest of a line, once its one amount with a currency code is taken out.
var (
	signedAmount  = regexp.MustCompile(`\p{Sc}\s*[0-9]|[0-9]\s*\p{Sc}`)
	codedAmount   = regexp.MustCompile(`[0-9]\s*([A-Z]{3})\b`)
	decimalAmount = regexp.MustCompile(`[0-9]\s*[.,]\s*[0-9]{2}\b`)
)

func namesMoney(text string) bool {
	return signedAmount.MatchString(text) || slices.ContainsFunc(codedAmount.FindAllStringSubmatch(text, -1), func(v []string) bool { return validCurrency(v[1]) })
}

func hasCurrency(amount string) bool {
	v := entityPrice.FindStringSubmatch(amount)
	return v != nil && validCurrency(v[1]+v[4])
}

func amount(raw string) string {
	whole, fraction, _ := strings.Cut(raw, ".")
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if f := strings.TrimRight(fraction, "0"); f != "" {
		return whole + "." + f
	}
	return whole
}

func visibleBlocks(passages seo.PassageSet) []visibleBlock {
	var out []visibleBlock
	hiddenCode := false // A hidden "USD" stands in or just before this line.
	for i, p := range passages.Items {
		if p.Hidden {
			hiddenCode = hiddenCode || validCurrency(p.Text)
			continue
		}
		if p.Excluded || p.Text == "" {
			continue
		}
		b := visibleBlock{p: p, words: entityWords(p.Text)}
		b.context = entityWords(p.Section+" "+p.TableHeader) + b.words
		b.period = period(b.context)
		b.basis = billingBasis(b.context)
		b.mentionsStock = mentionsStock(b.words)
		if p.Kind != "dt" && p.Kind != "table_header" && p.Kind != "tr" { // These hold labels, and the answer stands elsewhere: <dt>In stock</dt><dd>No</dd>.
			b.availability = stock(p.Text)
			if b.availability != "" && answeredNo(passages.Items, i) {
				b.availability = ""
			}
		}
		b.date = entityVisibleDate.FindString(p.Text)
		values := entityPrice.FindAllStringIndex(p.Text, -1)
		// "Updated DEC 25, 2026" is no price.
		values = slices.DeleteFunc(values, func(at []int) bool { return !hasCurrency(p.Text[at[0]:at[1]]) })
		// A second amount, or one without a currency code, such as "Was USD 999, now $899",
		// leaves the price open. The sign in "$899 USD" belongs to the amount.
		switch len(values) {
		case 0:
			b.unclearPrice = namesMoney(p.Text) || hiddenCode && strings.ContainsAny(p.Text, "0123456789")
		case 1:
			rest := p.Text[:values[0][0]] + "x" + p.Text[values[0][1]:]
			b.unclearPrice = namesMoney(rest) || decimalAmount.MatchString(rest) || hiddenCode && strings.ContainsAny(rest, "0123456789")
		default:
			b.unclearPrice = true
		}
		hiddenCode = false
		if len(values) == 1 && !b.unclearPrice {
			start, end := values[0][0], values[0][1]
			v := entityPrice.FindStringSubmatch(p.Text[start:end])
			b.currency, b.price = v[1], v[2]
			if b.price == "" {
				b.price, b.currency = v[3], v[4]
			}
			b.price = amount(strings.ReplaceAll(b.price, ",", ""))
			if end+1 < len(p.Text) && p.Text[end] == ',' && p.Text[end+1] >= '0' && p.Text[end+1] <= '9' ||
				v[1] != "" && !strings.Contains(v[2], ".") && digitAfter.MatchString(p.Text[end:]) || v[1] != "" && cutDecimal.MatchString(p.Text[start:]) || digitBefore.MatchString(p.Text[:start]) || v[3] != "" && !strings.Contains(v[3], ".") && digitAfter.MatchString(p.Text[end:]) {
				b.currency, b.price = "", ""
				b.unclearPrice = true
			}
			b.qualified = strings.Contains(b.words, " from ") || strings.Contains(b.words, " starting at ") || strings.Contains(b.words, " starts at ") || strings.Contains(b.words, " as low as ")
		}
		out = append(out, b)
	}
	return out
}

func (n *graphNode) contextValue(keys ...string) string {
	// Read a single nested price specification, never combine several tiers.
	if n == nil {
		return ""
	}
	for _, key := range keys {
		if v := n.first(key); v != "" {
			return v
		}
		if specs := n.fields["priceSpecification"]; len(specs) == 1 {
			if v := specs[0].target.first(key); v != "" {
				return v
			}
		}
		if v := n.parent.first(key); v != "" {
			return v
		}
	}
	return ""
}

func (n *graphNode) subject() string {
	for node, i := n, 0; node != nil && i < 3; node, i = node.parent, i+1 {
		for _, key := range []string{"name", "headline", "sku"} {
			if s := node.first(key); s != "" {
				return entityWords(s)
			}
		}
	}
	return ""
}

func checkEntityValue(name, value string) bool {
	switch name {
	case "price", "lowPrice", "highPrice", "minPrice", "maxPrice":
		return entityDecimal.MatchString(value)
	case "datePublished", "dateModified", "priceValidUntil", "validFrom", "validThrough":
		_, ok := parseDirectiveDate(value)
		return ok
	case "name", "headline", "identifier", "sku", "gtin", "isbn", "mpn", "priceCurrency", "unitText", "unitCode", "billingDuration", "availability", "author":
		return true
	}
	return false
}

func witness(b visibleBlock) *seo.EntityWitness {
	return &seo.EntityWitness{Passage: b.p.Order, Hash: b.p.Hash, Text: normalize.Redact(b.p.Text)}
}

func priceKey(key string) bool {
	switch key {
	case "price", "lowPrice", "highPrice", "minPrice", "maxPrice", "priceCurrency", "unitText", "unitCode", "billingDuration":
		return true
	}
	return false
}

func (g *entityGraph) inspectField(n *graphNode, key string, v graphValue, blocks []visibleBlock) {
	if v.value == "" {
		return
	}
	switch key {
	case "price", "lowPrice", "highPrice", "minPrice", "maxPrice", "datePublished", "dateModified", "validFrom", "validThrough", "priceValidUntil":
		if !checkEntityValue(key, v.value) {
			g.finding(seo.EntityFinding{Layer: "vocabulary", Source: v.source, Field: key, Value: v.value, State: "invalid", Code: "invalid_literal", Reason: "Expected a decimal amount or a recognized date in this field."})
			return
		}
	default:
		if !checkEntityValue(key, v.value) {
			return
		}
	}
	f := seo.EntityField{Name: key, Value: v.value, Source: v.source, State: "unknown"}
	if key == "priceCurrency" && !validCurrency(v.value) {
		g.finding(seo.EntityFinding{Layer: "provider", Source: v.source, Field: key, Value: v.value, State: "review", Code: "currency_format", Reason: "Check the currency code against the applicable offer profile."})
	}
	if !sameLanguage(v.locale, g.page.Locale) || len(blocks) == 0 {
		n.data.Fields = append(n.data.Fields, f)
		return
	}
	anchor := n.subject()
	money, currency := n.contextValue("price", "lowPrice", "minPrice"), n.contextValue("priceCurrency")
	expectedPeriod := period(entityWords(n.contextValue("billingDuration") + " " + n.contextValue("unitText") + " " + n.contextValue("unitCode")))
	expectedBasis := billingBasis(entityWords(n.contextValue("unitText")))
	expected := entityWords(v.value)
	var disagreement *seo.EntityWitness
	conflicting := 0
	seenSubject, unclear := false, false
	agrees := key != "availability" || stockAgrees(blocks, anchor, v.locale)
	for _, b := range blocks {
		if !sameLanguage(b.p.Locale, v.locale) {
			continue
		}
		matched, mismatch := false, false
		anchored := anchor != "  " && anchor != "" && strings.Contains(b.context, anchor)
		// "USD 899 2 in stock" can be 899 or 899.2. Then the shipping cost
		// below it says nothing about the price of the product.
		unclear = unclear || anchored && b.unclearPrice
		sameUnit := (expectedPeriod == "" || b.period == expectedPeriod) && (expectedBasis == "" || expectedBasis == b.basis)
		switch key {
		case "name", "headline", "identifier", "sku", "gtin", "isbn", "mpn", "author":
			matched = expected != "  " && strings.Contains(b.words, expected)
		case "price", "lowPrice", "minPrice", "highPrice", "maxPrice":
			if b.price == "" || !sameUnit || currency != "" && currency != b.currency {
				continue
			}
			matched = b.price == amount(v.value)
			mismatch = anchored && !matched
		case "priceCurrency":
			if b.currency == "" || !sameUnit {
				continue
			}
			// A changed amount does not erase a clear currency match on
			// the same labeled plan. Require comparable amounts to call a
			// contradictory currency, keeping unrelated offers separate.
			comparable := money == "" || b.price == amount(money)
			matched = b.currency == v.value && (anchored || comparable)
			mismatch = anchored && comparable && !matched
		case "unitText", "unitCode", "billingDuration":
			if b.price == "" && money != "" {
				continue
			}
			comparable := (money == "" || b.price == amount(money)) && (currency == "" || b.currency == currency)
			matched = (anchored || comparable) && sameUnit && (strings.Contains(b.context, expected) || expectedPeriod != "" && expectedPeriod == b.period)
			mismatch = anchored && comparable && !matched && (expectedPeriod != "" && b.period != "" && expectedPeriod != b.period || expectedBasis != "" && b.basis != "" && expectedBasis != b.basis)
		case "availability":
			s := stock(v.value)
			if b.availability == "" || s == "" || !agrees {
				continue
			}
			matched = sameStock(b.availability, s)
			mismatch = anchored && !matched
		default:
			at, _ := parseDirectiveDate(v.value)
			d := at.Format(time.DateOnly)
			matched = strings.Contains(b.p.Text, d)
			labelled := key == "datePublished" && strings.Contains(b.words, " published ") || key == "dateModified" && strings.Contains(b.words, " updated ")
			mismatch = anchored && labelled && b.date != "" && !matched
		}
		if anchored {
			seenSubject = true
		}
		if matched && (anchored || anchor == "" || key == "name" || key == "headline" || key == "author" || key == "identifier" || key == "sku") {
			f.State = "matched"
			f.Visible = witness(b)
			if b.qualified && key == "price" {
				g.finding(seo.EntityFinding{Layer: "visible", Source: v.source, Field: key, Value: v.value, Visible: f.Visible, State: "review", Code: "price_qualifier", Reason: "The passage presents a starting price. Check whether the offer describes the same conditions."})
			}
			break
		}
		if mismatch {
			conflicting++
			if disagreement == nil {
				disagreement = witness(b)
			}
		}
	}
	if f.Visible == nil {
		f.State = "unverified"
		if seenSubject && conflicting == 1 && !g.page.Truncated && !(unclear && priceKey(key)) {
			f.State = "conflict"
			f.Visible = disagreement
			g.finding(seo.EntityFinding{Layer: "visible", Source: v.source, Field: key, Value: v.value, Visible: f.Visible, State: "review", Code: "visible_conflict", Reason: "One same-subject passage differs. Verify the entity, period and conditions against both sources."})
		} else {
			g.finding(seo.EntityFinding{Layer: "visible", Source: v.source, Field: key, Value: v.value, State: "unknown", Code: "unverified_field", Reason: "No unambiguous match in the available same-language passages. Absence alone cannot establish an error."})
		}
	}
	n.data.Fields = append(n.data.Fields, f)
}

// AuditEntityPage consumes saved observations only. This review has no
// influence on any crawl score or release decision.
func AuditEntityPage(pageURL, locale string, markup *seo.EntityMarkup, blocks []seo.JSONLDRecord, passages *seo.PassageSet, profiles []seo.EntityProfile) seo.EntityPage {
	g := entityGraph{page: seo.EntityPage{URL: normalize.RedactURL(pageURL), Locale: locale, Markup: markup}, ids: map[string]*graphNode{}}
	g.parse(blocks)
	var visible []visibleBlock
	if passages != nil {
		g.page.PassagesObserved = true
		g.page.Truncated = g.page.Truncated || passages.Truncated
		if len(g.nodes) > 0 {
			visible = visibleBlocks(*passages)
		}
	}
	fields := 0
	for _, n := range g.nodes {
		g.profiles(n)
		if n.data.Vocabulary != "unsupported" {
			for _, key := range n.keys() {
				for _, v := range n.fields[key] {
					if fields >= 256 {
						g.page.Truncated = true
						break
					}
					g.inspectField(n, key, v, visible)
					fields++
				}
			}
		}
		g.page.Nodes = append(g.page.Nodes, n.data)
	}
	g.ownerChecks(profiles)
	return g.page
}
