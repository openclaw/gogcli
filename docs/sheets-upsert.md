# Keyed Sheets upserts

Use `sheets upsert` when automation and people maintain different columns of the same table.

```sh
gog sheets upsert SHEET_ID 'Data!A1:F500' --key id --columns status,score \
  --rows-json @rows.json --json
gog sheets upsert SHEET_ID 'Data!A1:F500' --key id --columns status,score \
  --rows-json @rows.json --apply --json
```

The input is an array of objects, for example `[{"id":"001","status":"done","score":3}]`. The first row of the explicit, bounded destination is its header. Use the exact sheet title and capitalization. The rectangle must fit the existing sheet grid and contain no merged cells, pivot anchors or Connected Sheets sources. Use literal headers and keys without smart chips. Header matching is exact and case-sensitive. Keys must be unique, nonempty literal strings on both sides; import identifiers as RAW text to preserve leading zeros.

Only named update columns are written on matched rows. The key is immutable on existing rows. Unselected columns, formatting, formulas, and rows absent from the input are left alone. A missing field or JSON null skips a cell; an empty string clears it. New keys are written after the last populated or annotated row within the provided bounds, with unselected columns left blank. No rows are deleted, reordered, or structurally inserted.

Duplicate headers or keys, unselected input fields, non-scalar fields, and capacity overflow fail before submitting any write. Preview is the default. Preview and `--dry-run` read the table and return exact cell updates without writing. Use `--apply` to write. The table is reread before applying. A change to either the entered or effective value stops the write. Upsert refuses visible generated results. Sheets can omit truly blank array results. Within the selected table, a blank target at or below and to the right of a formula is treated as a possible spill. Keep formulas to the right of writable columns and exclude all spill ranges, including spills from outside the table that the command cannot detect. Duplicate fields, Unicode replacement characters and numbers of magnitude 2^53 or larger are rejected. Use strings for precise identifiers. Sheets has no revision precondition for this batch, so a concurrent edit after the reread is still possible. Pause concurrent editing when row positions must remain stable. An API error can leave completion unknown: read the table before retrying.

Column headers are split only on commas; spaces inside a header are preserved. A single batch writes typed literal values to the original sheet ID. An empty string clears the stored value. Identical literals stay untouched. Upsert refuses to overwrite rich text, chips or formulas, including the source of an array result. Use null to leave those cells alone. Literal strings beginning with `=` are supported, including keys. Dry runs in JSON, text, and plain output include the planned cell ranges and values.
