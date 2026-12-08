package lsp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/easyp-tech/easyprotoc/protoc"
)

func (s *Server) computeCodeActions(ctx context.Context, params codeActionParams) []codeAction {
	if len(params.Context.Only) > 0 && !slices.Contains(params.Context.Only, "quickfix") {
		return []codeAction{}
	}

	uri := params.TextDocument.URI
	doc, ok := s.openDocs[uri]
	if !ok {
		return []codeAction{}
	}

	lines := strings.Split(string(doc.content), "\n")
	var actions []codeAction

	for _, diag := range params.Context.Diagnostics {
		if diag.Source != sourceLint {
			continue
		}

		// 1. IMPORT_USED: remove the entire unused import line.
		if diag.Code == "IMPORT_USED" {
			lineIdx := diag.Range.Start.Line
			if lineIdx >= 0 && lineIdx < len(lines) {
				delRange := lspRange{
					Start: lspPosition{Line: lineIdx, Character: 0},
					End:   lspPosition{Line: lineIdx + 1, Character: 0},
				}
				if lineIdx+1 >= len(lines) {
					delRange.End = lspPosition{Line: lineIdx, Character: len(lines[lineIdx])}
				}
				actions = append(actions, codeAction{
					Title:       "Remove unused import",
					Kind:        "quickfix",
					Diagnostics: []lspDiagnostic{diag},
					IsPreferred: true,
					Edit: &workspaceEdit{
						Changes: map[string][]lspTextEdit{
							uri: {{Range: delRange, NewText: ""}},
						},
					},
				})
			}
		}

		// 2. Case-convention lint fixes using safe RenameAt when possible.
		if converter := caseFixConverter(diag.Code); converter != nil {
			pos := protoc.LSPPosition{
				Line:      diag.Range.Start.Line,
				Character: diag.Range.Start.Character,
			}
			rng, curName, defPath, prepOK := s.ws.session.PrepareRenameAt(doc.canonical, pos)
			if prepOK && curName != "" && s.ws.isLocalFile(defPath) {
				fixed := converter(curName)
				if fixed != "" && fixed != curName {
					s.ws.ensureCandidatesForSymbol(ctx, curName)
					editsByFile, err := s.ws.session.RenameAt(doc.canonical, pos, fixed)
					if err == nil && len(editsByFile) > 0 {
						changes := s.protocEditsToWorkspaceChanges(editsByFile)
						if len(changes) > 0 {
							actions = append(actions, codeAction{
								Title:       fmt.Sprintf("Rename to '%s'", fixed),
								Kind:        "quickfix",
								Diagnostics: []lspDiagnostic{diag},
								IsPreferred: true,
								Edit:        &workspaceEdit{Changes: changes},
							})
						}
					} else {
						actions = append(actions, codeAction{
							Title:       fmt.Sprintf("Rename to '%s'", fixed),
							Kind:        "quickfix",
							Diagnostics: []lspDiagnostic{diag},
							IsPreferred: true,
							Edit: &workspaceEdit{
								Changes: map[string][]lspTextEdit{
									uri: {{Range: fromProtocRange(rng), NewText: fixed}},
								},
							},
						})
					}
				}
			}
		}

		// 3. Inline comment suppression when allow_comment_ignores: true in easyp.yaml.
		if s.ws.hasPolicy && s.ws.lintConfig.AllowCommentIgnores && diag.Code != "" {
			lineIdx := diag.Range.Start.Line
			if lineIdx >= 0 && lineIdx < len(lines) {
				indent := leadingWhitespace(lines[lineIdx])
				insertPos := lspPosition{Line: lineIdx, Character: 0}
				actions = append(actions, codeAction{
					Title:       fmt.Sprintf("Suppress %s with // easyp:disable %s", diag.Code, diag.Code),
					Kind:        "quickfix",
					Diagnostics: []lspDiagnostic{diag},
					Edit: &workspaceEdit{
						Changes: map[string][]lspTextEdit{
							uri: {{
								Range:   lspRange{Start: insertPos, End: insertPos},
								NewText: fmt.Sprintf("%s// easyp:disable %s\n", indent, diag.Code),
							}},
						},
					},
				})
			}
		}
	}

	if actions == nil {
		return []codeAction{}
	}
	return actions
}

func caseFixConverter(ruleCode string) func(string) string {
	switch ruleCode {
	case "FIELD_LOWER_SNAKE_CASE":
		return toLowerSnakeCase
	case "ENUM_VALUE_UPPER_SNAKE_CASE":
		return toUpperSnakeCase
	case "MESSAGE_PASCAL_CASE", "SERVICE_PASCAL_CASE", "RPC_PASCAL_CASE", "ENUM_PASCAL_CASE":
		return toPascalCase
	default:
		return nil
	}
}

func leadingWhitespace(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}

func splitIdentifierWords(s string) []string {
	runes := []rune(s)
	var words []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if r == '_' {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := cur[len(cur)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func toLowerSnakeCase(s string) string {
	words := splitIdentifierWords(s)
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
	return strings.Join(words, "_")
}

func toUpperSnakeCase(s string) string {
	words := splitIdentifierWords(s)
	for i, w := range words {
		words[i] = strings.ToUpper(w)
	}
	return strings.Join(words, "_")
}

func toPascalCase(s string) string {
	words := splitIdentifierWords(s)
	var b strings.Builder
	for _, w := range words {
		if w == "" {
			continue
		}
		runes := []rune(strings.ToLower(w))
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}
