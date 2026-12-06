# operator

The operator data of the imprint and the privacy page, loaded from the environment and written
into the served page. Rules for changing it. "Operator data of the legal pages" in
`docs/concepts/govue.md` is the spec.

## Scope

- It holds the `Operator` type, `Load`, `Validate`, `AttributeValue`, `Inject` and `Fill`, and
  nothing else. No imprint text, no privacy text, no page script and no HTTP handler.
- The surface is `Operator`, `Load`, `FieldError`, the `Err` sentinels, `MaxFieldLength`,
  `DefaultFile` and the `Env` constants. A new exported name needs a reason in the pull request.
- The required set is five variables and the optional set seven. Both are listed in the package
  doc and in the concept doc. A change to either is a change to every site that deploys with
  them, so it needs a reason and an update of both.
- The JSON tags of `Operator` are the contract with the site's page script. A rename breaks
  every site.

## Constraints

- The standard library plus `envconf`. Nothing else.
- No operator value in a log line or an error. Every error names the variable and the rule. A
  new check never formats the value into its message, not even a part of it.
- `Operator` prints as a fixed text through `String`, `GoString`, `Format` and `LogValue`. Never
  add a method that returns a field in a printable form besides `AttributeValue`.
- The fixed text holds when an `Operator` is passed to `fmt` or `slog` directly or sits in an
  exported field. It does not hold for `%p`, for a struct that holds it in an unexported field
  or for `encoding/json`, which write the values. The pattern for a site is a pointer in its own
  struct and the `Operator` itself as the log attribute. Never write "every verb" or "no value
  reaches a log" without this limit, and add no closure type like `database.Secret`.
- A value is refused, never repaired, by `Validate`: not trimmed, control characters and Unicode
  format characters (Cf, Zl, Zp) except the zero width joiners, the same rule as `mail`. `Load`
  trims first.
- A value reaches HTML through two writers only. `AttributeValue` is JSON, then
  `html.EscapeString`, for a double quoted attribute. `Fill` is `html.EscapeString` of one value,
  for a text node. Never concatenate a field into markup any other way. The placeholder of
  `Inject` must sit inside a quoted attribute, and the doc of `Inject` says so. It does not check
  this. A token of `Fill` must sit in text, never in an attribute, a script or a style.
- `Fill` scans once and never fills a value again. The tokens are `__GOVUE_OPERATOR_<NAME>__`,
  with `BEGIN_` and `END_` around an optional line, and the names are the JSON tags in upper
  snake case. A rename of a JSON tag renames its token and breaks every site.
- `Inject` refuses an invalid operator and a file without the placeholder. `Fill` refuses an
  invalid operator, a file without a token and every malformed or unknown token or line. `Fill`
  refuses a value holding `__GOVUE_OPERATOR_`, naming the variable and never the value. Never
  make any of these a warning.
- `Fill` and `Inject` share one overlay through `withFiles`. A new writer joins it the same way.
- The type stays comparable, so a site's test can compare two operators with `==`.
- Tests use fake environments and `testing/fstest`, no process environment and no file.
