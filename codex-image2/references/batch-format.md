# Batch JSONL format

Write one JSON object per line. Each job requires `prompt` and may override generation or output settings.

```jsonl
{"prompt":"A blue ceramic mug on white","out":"mug.png"}
{"prompt":"A red paper kite in a clear sky","size":"1536x1024","quality":"low","n":2,"out":"kite.png"}
```

Supported fields are `prompt`, `size`, `quality`, `n`, `out`, and `model`. Relative `out` paths are resolved under `--out-dir`. Blank lines are ignored.

For example, `"out":"posters/blue.png"` with `--out-dir assets` writes to `assets/posters/blue.png`. Relative paths cannot escape the output directory via `..`. Absolute paths are used as supplied.

Use unique output names. When `n` is greater than one, the CLI adds `-1`, `-2`, and so on before the extension. Identical prompts without `out` produce the same default name even if quality or model differs. Duplicate final paths reject the entire batch before any API calls, including with `--force`. Use `--dry-run` to check paths first.

With `--fail-fast`, no new jobs start after a failure is recorded. In-flight requests finish. The JSON summary counts `succeeded`, `failed` and `skipped`. Skipped jobs retain their original index and have `"skipped":true`. Any failure produces a nonzero exit code.
