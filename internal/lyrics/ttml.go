package lyrics

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// ParseTTML turns an Apple-Music-style TTML document into synced lines. Every
// span with a begin and an end is one timed word, and a plain timed paragraph
// is a line-synced line. Romanizations are skipped (molow handles romanization
// offline), while agents, background vocals (x-bg), and translations are kept.
func ParseTTML(src string) *Document {
	var root ttmlRoot
	if err := xml.Unmarshal([]byte(src), &root); err != nil {
		return nil
	}

	offset := ttmlOffset(src)
	lang := root.Lang
	if lang == "" {
		lang = root.Body.Lang
	}
	agents := ttmlAgentMap(root.Head.Meta.Agents)
	headTrans := ttmlHeadTranslations(root.Head.Meta)

	var lines []Line
	for _, div := range root.Body.Divs {
		lines = ttmlDivLines(div, offset, agents, headTrans, lines)
	}
	if len(lines) == 0 {
		return nil
	}
	setWordEnds(lines)

	return &Document{Lines: lines, Synced: true, Source: "ttml", Language: lang}
}

type ttmlRoot struct {
	XMLName xml.Name `xml:"tt"`
	Lang    string
	Head    ttmlHead `xml:"head"`
	Body    ttmlBody `xml:"body"`
}

func (r *ttmlRoot) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	r.Lang = ttmlAttr(start, "lang")
	type alias ttmlRoot
	var a struct {
		Head ttmlHead `xml:"head"`
		Body ttmlBody `xml:"body"`
	}
	if err := d.DecodeElement(&a, &start); err != nil {
		return err
	}
	r.Head = a.Head
	r.Body = a.Body
	return nil
}

type ttmlHead struct {
	Meta ttmlMetadata `xml:"metadata"`
}

type ttmlMetadata struct {
	Agents []ttmlAgent    `xml:"agent"`
	ITunes []ttmlITunes   `xml:"iTunesMetadata"`
	Trans  []ttmlTransSet `xml:"translations"`
}

type ttmlAgent struct {
	ID   string
	Type string
}

func (a *ttmlAgent) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	a.ID = ttmlAttr(start, "id")
	a.Type = ttmlAttr(start, "type")
	return d.Skip()
}

type ttmlITunes struct {
	Trans []ttmlTransSet `xml:"translations"`
}

type ttmlTransSet struct {
	Lang  string
	Items []ttmlTranslation `xml:"translation"`
}

func (ts *ttmlTransSet) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	ts.Lang = ttmlAttr(start, "lang")
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch node := tok.(type) {
		case xml.StartElement:
			if node.Name.Local == "translation" {
				var tr ttmlTranslation
				if err := d.DecodeElement(&tr, &node); err != nil {
					return err
				}
				ts.Items = append(ts.Items, tr)
			} else if err := d.Skip(); err != nil {
				return err
			}
		case xml.EndElement:
			if node.Name == start.Name {
				return nil
			}
		}
	}
}

type ttmlTranslation struct {
	Lang  string
	For   string
	Texts []ttmlTransText `xml:"text"`
}

func (tr *ttmlTranslation) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	tr.Lang = ttmlAttr(start, "lang")
	tr.For = ttmlAttr(start, "for")
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch node := tok.(type) {
		case xml.StartElement:
			if node.Name.Local == "text" {
				var txt ttmlTransText
				if err := d.DecodeElement(&txt, &node); err != nil {
					return err
				}
				tr.Texts = append(tr.Texts, txt)
			} else if err := d.Skip(); err != nil {
				return err
			}
		case xml.EndElement:
			if node.Name == start.Name {
				return nil
			}
		}
	}
}

type ttmlTransText struct {
	For  string
	Text string
}

func (tt *ttmlTransText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	tt.For = ttmlAttr(start, "for")
	txt, _, err := decodeMixedSpans(d, start)
	if err != nil {
		return err
	}
	tt.Text = strings.TrimSpace(txt)
	return nil
}

type ttmlBody struct {
	Lang string
	Divs []ttmlDiv `xml:"div"`
}

func (b *ttmlBody) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	b.Lang = ttmlAttr(start, "lang")
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch node := tok.(type) {
		case xml.StartElement:
			if node.Name.Local == "div" {
				var div ttmlDiv
				if err := d.DecodeElement(&div, &node); err != nil {
					return err
				}
				b.Divs = append(b.Divs, div)
			} else if err := d.Skip(); err != nil {
				return err
			}
		case xml.EndElement:
			if node.Name == start.Name {
				return nil
			}
		}
	}
}

type ttmlDiv struct {
	Agent string     `xml:"agent,attr"`
	Divs  []ttmlDiv  `xml:"div"`
	Paras []ttmlPara `xml:"p"`
}

func ttmlAgentMap(list []ttmlAgent) map[string]string {
	if len(list) == 0 {
		return nil
	}
	out := make(map[string]string, len(list))
	solo := 0
	for _, a := range list {
		if a.ID == "" {
			continue
		}
		if a.Type == "person" || a.Type == "character" {
			solo++
			out[a.ID] = "v" + strconv.Itoa(solo)
		} else {
			if strings.HasPrefix(a.ID, "v") && len(a.ID) > 1 {
				out[a.ID] = a.ID
			} else {
				out[a.ID] = "v1000"
			}
		}
	}
	return out
}

type ttmlHeadTrans struct {
	Lang string
	Text string
}

func ttmlHeadTranslations(meta ttmlMetadata) map[string]ttmlHeadTrans {
	sets := append([]ttmlTransSet{}, meta.Trans...)
	for _, it := range meta.ITunes {
		sets = append(sets, it.Trans...)
	}
	if len(sets) == 0 {
		return nil
	}
	out := make(map[string]ttmlHeadTrans)
	for _, set := range sets {
		for _, item := range set.Items {
			lang := item.Lang
			if lang == "" {
				lang = set.Lang
			}
			for _, t := range item.Texts {
				key := t.For
				if key == "" {
					key = item.For
				}
				if key == "" || t.Text == "" {
					continue
				}
				if _, exists := out[key]; !exists {
					out[key] = ttmlHeadTrans{Lang: lang, Text: t.Text}
				}
			}
		}
	}
	return out
}

// ttmlDivLines flattens the div tree in document order, inheriting the div's
// agent when a paragraph omits its own.
func ttmlDivLines(div ttmlDiv, offset float64, agents map[string]string, headTrans map[string]ttmlHeadTrans, out []Line) []Line {
	for _, p := range div.Paras {
		if p.Agent == "" {
			p.Agent = div.Agent
		}
		if line, ok := ttmlLine(p, offset, agents, headTrans); ok {
			out = append(out, line)
		}
	}
	for _, nested := range div.Divs {
		if nested.Agent == "" {
			nested.Agent = div.Agent
		}
		out = ttmlDivLines(nested, offset, agents, headTrans, out)
	}

	return out
}

type ttmlPara struct {
	Agent string
	Key   string
	Begin string
	End   string
	Text  string
	Spans []ttmlSpan
}

// UnmarshalXML keeps the paragraph's mixed content in order. A provider writes
// word spans separated by text nodes ("We're</span> <span>both") and splits a
// word into adjacent spans with nothing between them ("mir</span><span>a").
// Reading span text alone loses every space, so the real text is the spans and
// the text nodes together.
func (p *ttmlPara) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	p.Agent = ttmlAttr(start, "agent")
	p.Key = ttmlAttr(start, "key")
	p.Begin = ttmlAttr(start, "begin")
	p.End = ttmlAttr(start, "end")

	txt, spans, err := decodeMixedSpans(d, start)
	if err != nil {
		return err
	}
	p.Text = txt
	p.Spans = spans
	return nil
}

func decodeMixedSpans(d *xml.Decoder, start xml.StartElement) (string, []ttmlSpan, error) {
	var text strings.Builder
	var spans []ttmlSpan
	for {
		tok, err := d.Token()
		if err != nil {
			return "", nil, err
		}
		switch node := tok.(type) {
		case xml.StartElement:
			if node.Name.Local != "span" {
				if err := d.Skip(); err != nil {
					return "", nil, err
				}
				continue
			}
			var span ttmlSpan
			if err := d.DecodeElement(&span, &node); err != nil {
				return "", nil, err
			}
			spans = append(spans, span)
			if ttmlSpoken(span.Role) {
				text.WriteString(span.Text)
			}
		case xml.CharData:
			text.Write(node)
		case xml.EndElement:
			if node.Name == start.Name {
				return text.String(), spans, nil
			}
		}
	}
}

// ttmlSpoken reports whether a span belongs on the main lyric line.
func ttmlSpoken(role string) bool {
	switch role {
	case "x-bg", "x-translation", "x-roman":
		return false
	}

	return true
}

// ttmlAttr reads one attribute by local name, which is how the decoder matches
// them across the namespaces these documents use.
func ttmlAttr(start xml.StartElement, name string) string {
	for _, attr := range start.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}

	return ""
}

type ttmlSpan struct {
	Role  string
	Lang  string
	Begin string
	End   string
	Text  string
	Spans []ttmlSpan
}

func (s *ttmlSpan) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	s.Role = ttmlAttr(start, "role")
	s.Lang = ttmlAttr(start, "lang")
	s.Begin = ttmlAttr(start, "begin")
	s.End = ttmlAttr(start, "end")

	txt, spans, err := decodeMixedSpans(d, start)
	if err != nil {
		return err
	}
	s.Text = txt
	s.Spans = spans
	return nil
}

// ttmlOffset reads the head's `lyricOffset`, which is an attribute of a
// namespaced element the decoder's tag matching does not reliably reach. It
// shifts every timestamp the document carries.
func ttmlOffset(src string) float64 {
	const key = `lyricOffset="`
	i := strings.Index(src, key)
	if i < 0 {
		return 0
	}
	rest := src[i+len(key):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return 0
	}

	return ttmlTime(rest[:end])
}

// ttmlLine builds one line from a paragraph: the direct timed spans are the
// words, x-bg spans become Background, and x-translation / header translations
// populate Translation.
func ttmlLine(p ttmlPara, offset float64, agents map[string]string, headTrans map[string]ttmlHeadTrans) (Line, bool) {
	line := Line{TimeMs: toMs(ttmlTime(p.Begin) + offset)}
	if p.Agent != "" {
		if mapped, ok := agents[p.Agent]; ok {
			line.Agent = mapped
		} else {
			line.Agent = p.Agent
		}
	}

	for _, span := range p.Spans {
		switch span.Role {
		case "x-bg":
			bgText := strings.TrimSpace(span.Text)
			if bgText == "" {
				continue
			}
			if line.Background == nil {
				line.Background = &Background{Text: bgText}
			} else {
				line.Background.Text = strings.TrimSpace(line.Background.Text + " " + bgText)
			}
			line.Background.Words = append(line.Background.Words, collectSpanWords(span, offset)...)
			continue
		case "x-translation":
			tr := strings.TrimSpace(span.Text)
			if tr != "" && line.Translation == "" {
				line.Translation = tr
				line.TranslationLang = span.Lang
			}
			continue
		case "x-roman":
			continue
		}
		line.Words = append(line.Words, collectSpanWords(span, offset)...)
	}

	if line.Translation == "" && p.Key != "" {
		if ht, ok := headTrans[p.Key]; ok {
			line.Translation = ht.Text
			line.TranslationLang = ht.Lang
		}
	}

	// The paragraph's own mixed text owns the spacing; the word list only
	// holds the sung segments and cannot show where the gaps belong.
	line.Text = strings.TrimSpace(p.Text)
	if line.Text == "" && len(line.Words) > 0 {
		line.Text = joinWordTexts(line.Words)
	}
	if line.Text == "" || (p.Begin == "" && len(line.Words) == 0) {
		return Line{}, false
	}

	return line, true
}

func collectSpanWords(span ttmlSpan, offset float64) []Word {
	if len(span.Spans) > 0 {
		var words []Word
		for _, child := range span.Spans {
			if !ttmlSpoken(child.Role) {
				continue
			}
			words = append(words, collectSpanWords(child, offset)...)
		}
		return words
	}
	if span.Begin == "" || span.End == "" {
		return nil
	}
	text := strings.TrimSpace(span.Text)
	if text == "" {
		return nil
	}

	return []Word{{
		Text:    text,
		StartMs: toMs(ttmlTime(span.Begin) + offset),
		EndMs:   toMs(ttmlTime(span.End) + offset),
	}}
}

// ttmlTime reads the forms these documents mix: a decimal "12.34", a "12.34s",
// a millisecond "1234ms", and the clock "01:02:03.456". Anything unreadable
// is zero, which shifts nothing.
func ttmlTime(s string) float64 {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0
	}
	if strings.HasSuffix(s, "ms") {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "ms"), 64); err == nil {
			return v / 1000
		}

		return 0
	}
	if strings.HasSuffix(s, "s") {
		s = strings.TrimSuffix(s, "s")
	} else if strings.HasSuffix(s, "h") {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(s, "h"), 64); err == nil {
			return v * 3600
		}

		return 0
	}
	if strings.Contains(s, ":") {
		sec := 0.0
		for _, part := range strings.Split(s, ":") {
			v, err := strconv.ParseFloat(part, 64)
			if err != nil {
				return 0
			}
			sec = sec*60 + v
		}

		return sec
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}

	return 0
}

func toMs(sec float64) int64 {
	if sec <= 0 {
		return 0
	}

	return int64(sec*1000 + 0.5)
}
