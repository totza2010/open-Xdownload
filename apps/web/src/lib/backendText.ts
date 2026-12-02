import i18n from "./i18n";
import { backendMessages, backendTitles } from "./backendMessages";

const han = /[㐀-鿿]/;

interface Rule {
  pattern: RegExp;
  text: string;
  weight: number;
}

function compile(source: string, text: string, exact: boolean): Rule {
  // A trailing text verb is whatever follows in the message: leave it to other rules.
  // Its colon is optional too, because error groups show the part before it on its own.
  const prefix = !exact && /[:：]\s*%[swvq]$/.test(source);
  const key = exact ? source : prefix ? source.replace(/[:：]\s*%[swvq]$/, "") : source.replace(/%[swvq]$/, "");
  if (prefix) text = text.replace(/:\s*$/, "");
  let body = "";
  for (const part of key.split(/(%[dswvq])/)) {
    if (part === "%d") body += "(-?\\d+)";
    else if (/^%[swvq]$/.test(part)) body += exact ? "(.+)" : body.endsWith("@") ? "([A-Za-z0-9_]+)" : "([^\\n]+?)";
    else body += part.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");
  }
  return {
    pattern: new RegExp(exact ? `^${body}$` : prefix ? `${body}(?=\\s*[:：]|$)` : body, "gm"),
    text,
    weight: (key.match(/[㐀-鿿]/g) ?? []).length * 100 + key.length,
  };
}

// Longest first, so a fragment never breaks up a more specific message.
const compileAll = (entries: Record<string, string>, exact: boolean) =>
  Object.entries(entries)
    .map(([source, text]) => compile(source, text, exact))
    .sort((a, b) => b.weight - a.weight);

let messageRules: Rule[] | undefined;
let titleRules: Rule[] | undefined;
const cache = new Map<string, string>();

function render(template: string, groups: string[]) {
  return template.replace(/\{(\d)\}/g, (_match, index: string) => groups[Number(index)]);
}

function toEnglish(source: string) {
  messageRules ??= compileAll(backendMessages, false);
  let text = source;
  for (const rule of messageRules) {
    text = text.replace(rule.pattern, (...args) => render(rule.text, args.slice(1, -2) as string[]));
    if (!han.test(text)) break;
  }
  if (text === source) return source;
  const punctuation: Record<string, string> = { "：": ": ", "；": "; ", "，": ", ", "、": ", ", "。": ". ", "（": " (", "）": ")" };
  return text
    .replace(/[：；，、。（）] ?/g, match => punctuation[match[0]])
    .replace(/(auth_token) 和 (ct0)/g, "$1 and $2")
    .replace(/ {2,}/g, " ")
    .split("\n")
    .map(line => line.trim())
    .join("\n");
}

const passthrough = (text: string) => !i18n.language.startsWith("en") || !han.test(text);

/** Renders a backend status or error message in the active interface language. */
export function localizeBackend<T extends string | undefined>(text: T): T {
  if (!text || passthrough(text)) return text;
  let result = cache.get(text);
  if (result === undefined) {
    result = toEnglish(text);
    if (cache.size >= 500) cache.clear();
    cache.set(text, result);
  }
  return result as T;
}

/** Renders a backend-generated title; anything else (user-provided names) is returned unchanged. */
export function localizeTitle<T extends string | undefined>(title: T): T {
  if (!title || passthrough(title)) return title;
  titleRules ??= compileAll(backendTitles, true);
  for (const rule of titleRules) {
    rule.pattern.lastIndex = 0;
    const match = rule.pattern.exec(title);
    if (match) return render(rule.text, match.slice(1)) as T;
  }
  return title;
}
