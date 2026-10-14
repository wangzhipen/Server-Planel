package ai

import "github.com/dapenginfo/server-panel-v4/internal/textmatch"

func textTokens(value string) map[string]int { return textmatch.Tokens(value) }

func relevance(query map[string]int, text string) float64 { return textmatch.Relevance(query, text) }
