// Package textmatch scores how well a short query matches a text, for
// Chinese and English alike, without an index or embeddings.
package textmatch

import (
	"math"
	"strings"
	"unicode"
)

// Tokens splits text for matching: ASCII words (lower case, at least two
// characters) and overlapping character pairs for CJK text, which has no
// spaces between words. "nginx 访问很慢" gives nginx, 访问, 问很, 很慢.
func Tokens(value string) map[string]int {
	tokens := map[string]int{}
	var word []rune
	var han []rune
	flushWord := func() {
		if len(word) >= 2 {
			tokens[string(word)]++
		}
		word = word[:0]
	}
	flushHan := func() {
		if len(han) == 1 {
			tokens[string(han)]++
		}
		for i := 0; i+1 < len(han); i++ {
			tokens[string(han[i:i+2])]++
		}
		han = han[:0]
	}
	for _, r := range strings.ToLower(value) {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.':
			flushHan()
			word = append(word, r)
		default:
			flushWord()
			flushHan()
		}
	}
	flushWord()
	flushHan()
	for token := range tokens {
		if stopTokens[token] {
			delete(tokens, token)
		}
	}
	return tokens
}

var stopTokens = map[string]bool{"的": true, "了": true, "是": true, "我": true, "你": true, "一下": true, "帮我": true, "请问": true, "怎么": true, "什么": true, "这个": true, "那个": true, "the": true, "and": true, "is": true, "to": true, "of": true, "for": true, "a": true}

// Relevance is the share of the query's tokens found in the text, weighted
// toward rarer (longer) tokens, from 0 (nothing in common) to 1.
func Relevance(query map[string]int, text string) float64 {
	if len(query) == 0 {
		return 0
	}
	have := Tokens(text)
	var matched, total float64
	for token := range query {
		weight := math.Min(float64(len([]rune(token))), 6)
		total += weight
		if have[token] > 0 {
			matched += weight
		}
	}
	if total == 0 {
		return 0
	}
	return matched / total
}
