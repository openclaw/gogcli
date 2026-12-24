# Parser cases unique to the older Markdown fixtures. Use --dry-run.
s/QQQ_TITLE_QQQ/# SEDMAT Comprehensive Test v7/
s/QQQ_CHECK1_QQQ/+ Unchecked task one/
s/QQQ_CHECK2_QQQ/+ Unchecked task two/
s/QQQ_RHELLO_QQQ/Hello World 2026/
s/QQQ_REMAIL_QQQ/contact: john.doe@example.com/
s/QQQ_RNUMBER_QQQ/The price is 500 dollars/
s/QQQ_RCHARCLASS_QQQ/Classes: AAABBBCCC/
s/QQQ_RWORD_QQQ/Words: apple banana cherry/
s/xaa/XXX/g
s/yaa/YYY/g
s/zaa/ZZZ/g
s/[A]{3}[B]{3}[C]{3}/Three-As Three-Bs Three-Cs/
s/QQQ_BACKREF_QQQ/Name: John Smith/
s/QQQ_AMPERSAND_QQQ/Amp: MATCHME/
s/(John) (Smith)/$2, $1/
s/([a-z.]+)@([a-z.]+)/$1 at $2/
s/(\d+) dollars/\$$1.00/
s/QQQ_ESCMD_QQQ/Literal: \*asterisks\* and \#hashes/
s/QQQ_ESCSLASH_QQQ/Path: \/usr\/local\/bin/
s/QQQ_TPIPE1_QQQ/| Col A | Col B |\n| Data 1 | Data 2 |\n| Data 3 | Data 4 |/
s/QQQ_TPIPE2_QQQ/| **Feature** | **Status** | **Notes** |\n|---|---|---|\n| Headings | Done | H1-H6 |\n| Tables | Done | Pipe syntax |\n| Regex | Done | All ops |/
s/QQQ_TEXPLICIT_QQQ/|3x4|/
s/QQQ_TMERGE_QQQ/|4x3|/
s/QQQ_TCELLOPS_QQQ/|3x3|/
s/QQQ_IMAGE_QQQ/![Google Logo](https:\/\/www.google.com\/images\/branding\/googlelogo\/2x\/googlelogo_color_272x92dp.png)/
s/QQQ_SECHEAD_QQQ/## Results \& Summary/
s/QQQ_H3BOLD_QQQ/### Heading and Bold Test/
s/QQQ_MULTILINE_QQQ/Line one of insert\nLine two of insert\nLine three of insert/
s/QQQ_FINAL_QQQ/End of SEDMAT v7 comprehensive test/
s/HRULE_BEFORE/---/
s/HRULE_AFTER/Some text after the rule/
s/BLOCKQUOTE_SIMPLE/> This is a simple blockquote/
s/BLOCKQUOTE_LONG/> The only way to do great work is to love what you do. — Steve Jobs/
s/CODEBLOCK_JS/```js\nfunction greet(name) {\n  return `Hello, \${name}!`;\n}\n```/
s/CODEBLOCK_GO/```go\nfunc main() {\n  fmt.Println("Hello")\n}\n```/
s/NESTED_BULLET_L0/- Top level item/
s/NESTED_BULLET_L1/  - First nested item/
s/NESTED_BULLET_L2/    - Second nested item/
s/NESTED_NUM_L0/1. First item/
s/NESTED_NUM_L1/  1. Nested numbered/
s/SUPER_WHOLE/^{TM}/
s/SUPER_INLINE/E = mc^{2}/
s/SUPER_MULTI/x^{2} + y^{2} = z^{2}/
s/SUB_WHOLE/~{0}/
s/SUB_INLINE/H~{2}O/
s/SUB_MULTI/C~{6}H~{12}O~{6}/
s/FOOTNOTE_SIMPLE/[^This is a simple footnote]/
s/FOOTNOTE_LONG/[^According to research published in Nature, 2024]/
s/COMBO_BOLD_SUPER/**Energy**/
s/COMBO_HEADING_RULE/## Section Divider/
s/COMBO_BLOCKQUOTE_NESTED/> To be or not to be/
s/COMBO_CODE_BLOCK/```\nconst x = 42;\n```/
s/FINAL_LINE/--- v8 test complete ---/
s/QQQ_TITLE_QQQ/# SEDMAT Comprehensive Test v9/
s/QQQ_NESTED_BL0_QQQ/- Top level bullet/
s/QQQ_NESTED_BL1_QQQ/  - Nested bullet level 1/
s/QQQ_NESTED_BL2_QQQ/    - Nested bullet level 2/
s/QQQ_NESTED_NL0_QQQ/1. Top level numbered/
s/QQQ_NESTED_NL1_QQQ/  1. Nested numbered level 1/
s/QQQ_HRULE_AFTER_QQQ/Text after the horizontal rule/
s/QQQ_CODEBLOCK1_QQQ/```js\nfunction greet(name) {\n  return `Hello, \${name}!`;\n}\n```/
s/QQQ_SUPER_WHOLE_QQQ/^{TM}/
s/QQQ_SUPER_MULTI_QQQ/x^{2} + y^{2} = z^{2}/
s/QQQ_COMBO_BOLDSUPER_QQQ/**Energy**/
s/QQQ_COMBO_CODEBLOCK_QQQ/```\nconst x = 42;\n```/
s/QQQ_COMBO_BQNEST_QQQ/> To be or not to be/
s/QQQ_FINAL_QQQ/End of SEDMAT v9 comprehensive test/
