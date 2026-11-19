# Translations

The English [README](../../README.md) is the source of truth. These translations
cover the README only; the rest of the documentation is in English.

| Language | File |
| --- | --- |
| 简体中文 (Simplified Chinese) | [README.zh-CN.md](README.zh-CN.md) |
| 日本語 (Japanese) | [README.ja.md](README.ja.md) |
| 한국어 (Korean) | [README.ko.md](README.ko.md) |
| Español (Spanish) | [README.es.md](README.es.md) |
| Português, Brasil (Brazilian Portuguese) | [README.pt-BR.md](README.pt-BR.md) |
| Deutsch (German) | [README.de.md](README.de.md) |
| Français (French) | [README.fr.md](README.fr.md) |

## Improving or adding a translation

1. Edit or add `docs/i18n/README.<language tag>.md`, using a
   [BCP 47](https://www.rfc-editor.org/info/bcp47) tag such as `pt-BR`.
2. Keep the section order, code blocks, commands and links of the English README.
   Translate prose only.
3. Add the language to the switcher line of every README and to the table above.
4. Run `make dash-lint`: no em dashes, en dashes or ellipsis characters.

When the English README changes, a pull request that only updates the English file is
fine; translations may lag behind and say so at the top.
