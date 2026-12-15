// Completion while typing, without a language server: the language's own
// keywords and snippets (Python, JS/TS, Go, SQL, CSS and HTML bring theirs
// with the language package; the others are listed here) and the words
// already in the file. Typing "im" in Python offers "import"; Enter or Tab
// takes it. With a language server running, its answers come first and the
// file's words are left out.
import { autocompletion, snippetCompletion, type Completion, type CompletionContext, type CompletionResult } from "@codemirror/autocomplete";
import { syntaxTree } from "@codemirror/language";
import { EditorState, type Extension, type Text } from "@codemirror/state";

const words = (list: string) => list.trim().split(/\s+/);

/** Keywords for languages whose CodeMirror package offers none. */
export const KEYWORDS: Record<string, string[]> = {
  typescript: words("interface type enum implements readonly private public protected abstract namespace declare keyof as satisfies async await import export from"),
  tsx: words("interface type enum implements readonly private public protected abstract namespace declare keyof as satisfies async await import export from"),
  javascript: words("async await import export from"),
  jsx: words("async await import export from"),
  java: words("abstract assert boolean break byte case catch char class const continue default do double else enum extends final finally float for goto if implements import instanceof int interface long native new package private protected public return short static strictfp super switch synchronized this throw throws transient try var void volatile while record sealed permits yield true false null String Override System"),
  php: words("abstract and array as break callable case catch class clone const continue declare default do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile enum extends final finally fn for foreach function global goto if implements include include_once instanceof insteadof interface isset list match namespace new or print private protected public readonly require require_once return static switch throw trait try unset use var while yield true false null self parent"),
  rust: words("as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while Some None Ok Err Option Result Vec String Box println format vec"),
  cpp: words("alignas alignof auto bool break case catch char class const constexpr const_cast continue decltype default delete do double dynamic_cast else enum explicit export extern false float for friend goto if inline int long mutable namespace new noexcept nullptr operator private protected public register reinterpret_cast return short signed sizeof static static_assert static_cast struct switch template this throw true try typedef typeid typename union unsigned using virtual void volatile while include define ifdef ifndef endif pragma std string vector cout cin endl"),
  csharp: words("abstract as async await base bool break byte case catch char checked class const continue decimal default delegate do double else enum event explicit extern false finally fixed float for foreach goto if implicit in int interface internal is lock long namespace new null object operator out override params private protected public readonly record ref return sbyte sealed short sizeof static string struct switch this throw true try typeof uint ulong unchecked unsafe ushort using var virtual void volatile while yield get set init Console"),
  kotlin: words("as break class continue do else false for fun if in interface is null object package return super this throw true try typealias val var when while by catch constructor data enum finally get import init lateinit open override private protected public sealed set suspend companion inline internal println"),
  scala: words("abstract case catch class def do else extends false final finally for forSome if implicit import lazy match new null object override package private protected return sealed super this throw trait try true type val var while with yield given using enum then println"),
  dart: words("abstract as assert async await break case catch class const continue default do dynamic else enum export extends extension external factory false final finally for get if implements import in is late library mixin new null on operator part required rethrow return set show static super switch sync this throw true try typedef var void while with yield print"),
  shell: words("if then else elif fi for while until do done case esac in function return local export readonly declare unset shift echo printf read exit source alias cd test true false"),
  powershell: words("begin break catch class continue data do dynamicparam else elseif end enum exit filter finally for foreach function if in param process return switch throw trap try until using while Write-Host Write-Output Get-Item Get-ChildItem Set-Location Test-Path"),
  ruby: words("alias and begin break case class def defined do else elsif end ensure false for if in module next nil not or redo rescue retry return self super then true undef unless until when while yield require attr_accessor puts"),
  lua: words("and break do else elseif end false for function goto if in local nil not or repeat return then true until while require print pairs ipairs"),
  dockerfile: words("FROM RUN CMD LABEL EXPOSE ENV ADD COPY ENTRYPOINT VOLUME USER WORKDIR ARG ONBUILD STOPSIGNAL HEALTHCHECK SHELL AS"),
  nginx: words("server location listen server_name root index try_files proxy_pass proxy_set_header return rewrite include upstream ssl_certificate ssl_certificate_key access_log error_log gzip client_max_body_size add_header fastcgi_pass alias"),
};

/** Snippets for the languages above; ${} marks the places Tab moves to. */
export const SNIPPETS: Record<string, Array<[string, string, string]>> = {
  java: [["main", "public static void main(String[] args) {\n\t${}\n}", "main method"], ["sout", "System.out.println(${});", "print a line"], ["fori", "for (int ${i} = 0; ${i} < ${n}; ${i}++) {\n\t${}\n}", "for loop"]],
  php: [["function", "function ${name}(${}) {\n\t${}\n}", "function"], ["foreach", "foreach (${items} as ${item}) {\n\t${}\n}", "foreach loop"]],
  rust: [["fn", "fn ${name}(${}) {\n\t${}\n}", "function"], ["match", "match ${value} {\n\t${} => ${},\n}", "match"], ["impl", "impl ${Type} {\n\t${}\n}", "impl block"]],
  cpp: [["main", "int main() {\n\t${}\n\treturn 0;\n}", "main function"], ["fori", "for (int ${i} = 0; ${i} < ${n}; ++${i}) {\n\t${}\n}", "for loop"]],
  csharp: [["cw", "Console.WriteLine(${});", "print a line"], ["prop", "public ${int} ${Name} { get; set; }", "property"]],
  kotlin: [["fun", "fun ${name}(${}) {\n\t${}\n}", "function"]],
  shell: [["if", "if [ ${} ]; then\n\t${}\nfi", "if block"], ["for", "for ${item} in ${}; do\n\t${}\ndone", "for loop"], ["function", "${name}() {\n\t${}\n}", "function"]],
  ruby: [["def", "def ${name}\n\t${}\nend", "method"]],
  lua: [["function", "function ${name}(${})\n\t${}\nend", "function"]],
};

// Keywords the language packages offer themselves (Python, JS/TS, Go, SQL),
// with those above: a word in the file that is one of them is not offered
// twice.
const KNOWN = new Set([
  ...Object.values(KEYWORDS).flat(),
  ...words("import from def class return if elif else for while in not and or is None True False with as try except finally raise lambda yield pass break continue global nonlocal assert del async await print self"),
  ...words("function const let var new this typeof instanceof export default switch case break continue return throw try catch finally null undefined true false void delete extends super static get set"),
  ...words("package func go defer chan map struct interface select range type fallthrough nil make append len cap"),
  ...words("select from where insert update delete into values create table alter drop join left right inner outer group order by having limit SELECT FROM WHERE INSERT UPDATE DELETE INTO VALUES CREATE TABLE JOIN GROUP ORDER BY LIMIT"),
]);

const IDENT = /[\p{L}_$][\p{L}\p{N}_$]*$/u;
const WORD = /[\p{L}_$][\p{L}\p{N}_$]{2,}/gu;
const MAX_WORDS = 3000;
const MAX_SCAN = 400_000;

/** The words in a document (three letters or more), cached per version. */
const wordCache = new WeakMap<Text, string[]>();
export function documentWords(doc: Text): string[] {
  const known = wordCache.get(doc);
  if (known) return known;
  const text = doc.length > MAX_SCAN ? doc.sliceString(0, MAX_SCAN) : doc.toString();
  const seen = new Set<string>();
  for (const match of text.matchAll(WORD)) {
    seen.add(match[0]);
    if (seen.size >= MAX_WORDS) break;
  }
  const list = [...seen];
  wordCache.set(doc, list);
  return list;
}

const optionCache = new Map<string, Completion[]>();
function languageOptions(language: string): Completion[] {
  const known = optionCache.get(language);
  if (known) return known;
  const options: Completion[] = [
    ...(KEYWORDS[language] || []).map((label) => ({ label, type: "keyword" })),
    ...(SNIPPETS[language] || []).map(([label, body, detail]) => snippetCompletion(body, { label, detail, type: "text" })),
  ];
  optionCache.set(language, options);
  return options;
}

/** Inside a string or a comment, nothing is offered unless asked (Ctrl+Space). */
function inTextOrComment(context: CompletionContext) {
  const node = syntaxTree(context.state).resolveInner(context.pos, -1);
  return /String|Comment|Template|Regexp/i.test(node.type.name);
}

export function basicSource(language: { current: string }, lspOn: { current: boolean }) {
  return (context: CompletionContext): CompletionResult | null => {
    const word = context.matchBefore(IDENT);
    if (!word && !context.explicit) return null;
    if (!context.explicit && inTextOrComment(context)) return null;
    const from = word ? word.from : context.pos;
    const typed = word ? word.text : "";
    const options: Completion[] = [...languageOptions(language.current)];
    if (!lspOn.current) {
      for (const label of documentWords(context.state.doc)) {
        if (label !== typed && !KNOWN.has(label)) options.push({ label, type: "text", boost: -10 });
      }
    }
    return options.length ? { from, options, validFor: /^[\p{L}\p{N}_$]*$/u } : null;
  };
}

/** Completion for an editor: the language package's own, this file's and,
 * when on, the language server's (registered by editor-lsp). */
export function basicCompletion(language: { current: string }, lspOn: { current: boolean }): Extension {
  // One function for the editor's life: completion tells sources apart by
  // identity, and a new one on every look made each keystroke start over
  // (the list never opened).
  const source = basicSource(language, lspOn);
  return [
    autocompletion({ activateOnTypingDelay: 60, maxRenderedOptions: 60 }),
    EditorState.languageData.of(() => [{ autocomplete: source }]),
  ];
}
