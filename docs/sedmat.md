# Format Google Docs with Sedmat

Use `gog docs sed` to find text and replace it with formatted content. Start
with `--dry-run` to parse the expressions locally. It reports syntax and regex
errors without reading the document or checking whether anything matches.

```bash
gog docs sed "$doc" 's/draft/{b}final/' --dry-run
gog docs sed "$doc" -e 's/title/{h=t}My Report/' -e 's/draft/{b c=green}final/'
echo 's/foo/{b}bar/' | gog docs sed "$doc"
```

The CLI reads the positional expression first, then repeated `-e` flags, then
the expressions in `-f`. It reads piped input only if those sources supplied no
expressions. See [Batch mode](#batch-mode) for a file example.

## Brace syntax

Put a brace block before or after the replacement text.

```text
s/text/{b}hello/                     # braces before (default)
s/text/hello{b}/                     # braces after — same result
s/text/{c=red}warning{b}/           # before and after
```

### Boolean Flags

| Key | Long | Effect |
|-----|------|--------|
| `b` | `bold` | **Bold** |
| `i` | `italic` | *Italic* |
| `_` | `underline` | Underline |
| `-` | `strike` | ~~Strikethrough~~ |
| `#` | `code` | `Monospace` (Courier New + grey bg) |
| `^` | `sup` | Superscript |
| `,` | `sub` | Subscript |
| `w` | `smallcaps` | Small Caps |

Negate a flag with `!`. Use `{!b}` to remove bold and `{!i}` to remove italic.

```text
s/hello/{b}hello/                    # bold
s/world/{i _}world/                  # italic + underline
s/note/{b i}note/                    # bold + italic
s/draft/{-}draft/                    # strikethrough
s/code/{#}code/                      # monospace
s/TM/{^}TM/                         # superscript
s/H2O/H{sub=2}O/                     # subscript
s/Title/{w}Title/                    # small caps
s/loud/{!b}loud/                     # remove bold
```

### Key=Value Properties

| Key | Long | Value | Effect |
|-----|------|-------|--------|
| `c` | `color` | hex/name | Text color |
| `z` | `bg` | hex/name | Background/highlight |
| `f` | `font` | name | Font family |
| `s` | `size` | pt | Font size |
| `u` | `url` | URL | Hyperlink |
| `h` | `heading` | 1-6/t/s | Heading level (t=title, s=subtitle) |
| `a` | `align` | left/center/right/justify | Paragraph alignment |
| `l` | `leading` | multiplier | Line spacing, e.g. `1.5` for 150% |
| `n` | `indent` | level | Indentation, 36 points per level |
| `p` | `spacing` | before,after | Paragraph spacing (pt) |
| `x` | `width` | pt | Image width |
| `y` | `height` | pt | Image height |

```text
s/error/{c=red}error/                # red text
s/warning/{z=#FFFF00}warning/        # yellow highlight
s/title/{f=Georgia s=24}title/       # Georgia 24pt
s/heading/{h=2}heading/              # Heading 2
s/TITLE/{h=t}TITLE/                  # Title style
s/click here/{u=https:\/\/example.com}click here/  # hyperlink
s/para/{a=center}para/               # center align
s/note/{p=12,6}note/                 # 12pt before, 6pt after
s/body/{l=1.5 n=1}body/             # line spacing and indent
```

The parser accepts `opacity`, `kerning` and `effect`, but they do not set Docs text styles.

### Combine styles

Combine any flags and properties in one brace block:

```text
s/heading/{b f=Montserrat s=18}heading/
s/title/{h=3 f=Georgia s=22 c=#333333}title/
s/link/{b i u=https:\/\/example.com}link/
```

### Clear Formatting

```text
s/messy/{0}messy/                    # strip all formatting
```

### Bookmarks & Internal Links

```text
s/Chapter 1/{@=ch1}Chapter 1/       # create bookmark anchor
s/see chapter 1/{u=#ch1}see chapter 1/  # link to bookmark
```

## Structural Commands (Brace)

### Breaks

```text
s/PAGEBREAK/{+=p}PAGEBREAK/         # page break
s/COLBREAK/{+=c}COLBREAK/           # column break
s/SECBREAK/{+=s}SECBREAK/           # section break
```

### Tables

```text
s/placeholder/{T=4x3}placeholder/           # 4 rows × 3 cols
s/placeholder/{T=4x3:header}placeholder/    # with header row
```

### Checkboxes

Docs creates unchecked boxes even when you use `{check=y}`. Check them in the editor.

```text
s/task/{check}task/                  # unchecked checkbox
s/todo/{check=n}todo/               # explicitly unchecked
```

### Images

```text
s/placeholder/{img=https:\/\/example.com\/photo.jpg}placeholder/
s/placeholder/{img=https:\/\/example.com\/photo.jpg x=400}placeholder/
s/placeholder/{img=https:\/\/example.com\/photo.jpg x=200 y=68}placeholder/
```

## Legacy Markdown Syntax

### Headings

```text
s/text/# Heading 1/
s/text/## Heading 2/
s/text/### Heading 3/
s/text/#### Heading 4/
s/text/##### Heading 5/
s/text/###### Heading 6/
```

### Inline Styles

```text
s/text/**bold**/
s/text/*italic*/
s/text/***bold italic***/
s/text/~~strikethrough~~/
s/text/`monospace`/
```

### Links & Images

```text
s/text/[link text](https:\/\/example.com)/
s/placeholder/![alt](https:\/\/example.com\/img.png)/
s/placeholder/![alt](https:\/\/example.com\/img.png){width=400 height=200}/
```

### Lists

```text
s/text/- bullet item/
s/text/1. numbered item/
s/text/  - nested bullet (2 spaces per level)/
```

### Blocks

```text
s/text/---/                          # horizontal rule
s/text/> blockquote text/
```

### Code Blocks

````text
s/text/```\ncode line 1\ncode line 2\n```/
````

### Footnotes

```text
s/FOOTNOTE/[^Source citation]/
```

### Pipe Tables

```text
s/placeholder/| Col A | Col B |\n| data1 | data2 |/
```

## Sed Commands

### Substitution

```text
s/pattern/replacement/               # first match
s/pattern/replacement/g              # all matches (global)
s/pattern/replacement/i              # case-insensitive
s/pattern/replacement/2              # nth match only
s/pattern/replacement/m              # multiline (^/$ match line boundaries)
s/pattern/replacement/gi             # combine flags
```

### Delete, Append, Insert, Transliterate

```text
d/pattern/                           # delete lines matching pattern
a/pattern/new text/                  # append text after matching lines
i/pattern/new text/                  # insert text before matching lines
y/abc/xyz/                           # transliterate a→x, b→y, c→z
```

### Back-references

```text
s/(important)/{b}$1/                 # capture + format
s/([A-Z]{2,})/{b}$1/g               # bold all caps words
s/"([^"]+)"/{i}$1/g                 # italicize quoted text
s/hello/{b}&/                        # & = whole match
```

### Positional Insert

```text
s/^$/Initial content/                # empty doc only
s/^/Prepended text\n/                # beginning of doc
s/$/\nAppended text/                 # end of doc
```

## Table Operations

Tables are numbered in document order (1-indexed). Use `|-1|` for last, `|*|` for all.

### Cell References

```text
s/|1|[1,1]/{b}Header/               # row 1, col 1
s/|1|[2,3]/value/                    # row 2, col 3
s/|1|[1,*]/{b}&/                     # bold entire row (wildcard)
s/|1|[*,2]/data/                     # set entire column
```

### Add Rows & Columns

```text
s/|1|[+1,0]//                        # append row
s/|1|[0,+1]//                        # append column
```

### Merge & Split

```text
s/|1|[1,1:1,3]/merge/               # merge cells row1 col1-3
s/|1|[2,2]/split/                    # split merged cell
```

### Delete Tables

```text
s/|1|//                              # delete first table
s/|*|//                              # delete all tables
```

## Image References

Use `!(*)` to select every image. You can check the selector with `gog docs sed example --dry-run 's/!(*)//g'` without editing a document.

```text
s/!(1)/!(https:\/\/new.png)/         # replace 1st image
s/!(-1)//                            # delete last image
s/!(*)/!(https:\/\/placeholder.png)/g  # replace all images
s/![logo]/!(https:\/\/new-logo.png)/ # match by alt text
```

## Paragraph Addressing

Target specific paragraphs by number using address prefixes. Use `gog docs structure` to see paragraph numbers.

```bash
# Introspection — see paragraph numbers, types, and content
gog docs structure "$doc"              # show numbered structure
gog docs cat "$doc" -N                 # cat with [N] prefixes

# Delete by paragraph number
gog docs sed "$doc" '5d'              # delete paragraph 5
gog docs sed "$doc" '3,7d'            # delete paragraphs 3-7
gog docs sed "$doc" '$d'              # delete last paragraph

# Substitute within addressed paragraphs
gog docs sed "$doc" '5s/.*/New text/' # replace all text in paragraph 5
gog docs sed "$doc" '3,7s/old/new/g' # replace within paragraphs 3-7

# Insert/Append around addressed paragraphs
gog docs sed "$doc" '5a/New line/'    # append after paragraph 5
gog docs sed "$doc" '3i/Before text/' # insert before paragraph 3
gog docs sed "$doc" '$a/Last line/'   # append after last paragraph
```

### Address Syntax

| Address | Meaning |
|---------|---------|
| `N` | Paragraph number N (1-based) |
| `N,M` | Range from paragraph N to M |
| `$` | Last paragraph |
| `N,$` | From paragraph N to end |

### Multi-Tab Support

```bash
gog docs structure "$doc" --tab "Sheet1"
gog docs sed "$doc" --tab "Sheet1" '3d'
```

## Batch mode

Use one expression per line. Blank lines and lines starting with `#` are
ignored. Preview the file before applying it.

```bash
cat > format-doc.sed <<'EOF'
s/QQQ_TITLE/{h=t}Report Title/
s/QQQ_AUTHOR/{i c=gray}John Doe/
s/QQQ_DATE/2026-02-22/
EOF

gog docs sed "$doc" -a "$account" -f format-doc.sed --dry-run
gog docs sed "$doc" -a "$account" -f format-doc.sed
```

To start from a plain text file, use `gog docs write "$doc" --file seed.txt --replace`
on a disposable document. This replaces its body. The `-f` flag on `docs sed`
expects expressions. The global `-p` flag selects plain output.

See the [command reference](commands/gog-docs-sed.md) for flags,
[Docs editing](docs-editing.md) for other edits, and
[sedmat.org](https://sedmat.org) for the language specification.
