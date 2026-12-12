# Offline multilingual story experiment

Nothing in this experiment is built into the reader. The Go adapter requires
the `storybench` tag; the Python worker uses its own uv environment. Run from
the repository root on macOS or Linux with uv, curl and Python 3.13 (uv can
install it). The first command requires network access. No feeds are read
during setup.

```sh
uv run --no-project --script test/storybench/bench.py --prepare
go test -tags storybench ./cmd/rss -run '^TestStoryBench$' -v -count=1
```

Preparation downloads a pinned [Xenova ONNX export](https://huggingface.co/Xenova/multilingual-e5-small)
of [multilingual-e5-small](https://huggingface.co/intfloat/multilingual-e5-small)
and its tokenizer (~135 MB together) to ignored `.tools/storybench/`. SHA-256
is checked before loading. The test invokes uv offline, does not call an
inference service and does not persist titles or vectors. To remove the
model, delete that directory. Python packages are in uv's separate cache.

## Optional subscription replay

```sh
STORYBENCH_AS_OF=2026-12-12T18:00:00Z \
  go test -tags storybench ./cmd/rss -run '^TestStoryBench$' -v -count=1
```

Choose a past RFC3339 cutoff with stored coverage. This requires the configured
server running: IPC reads only, no direct database fallback. The adapter uses
the same publication replay and selection as `edition stories --days 14`.
Titles go to the local worker via stdin, with numerical IDs, source ordinals,
group assignments and pair eligibility. It embeds each distinct title once
across the replay and counts distinct article pairs, not daily appearances.
There are no ground-truth labels for live articles. Set `STORYBENCH_REVIEW=1`
only for private inspection: it prints **actual headlines** for up to 25 added
pairs per mode to the test log. Do not publish those logs.

## Method

- Base and Vocab are the actual Go story engine without and with the English
  vocabulary. E5 uses just headline embeddings and the 72-hour window.
  Hybrid starts with the vocabulary groups. New pairs must be within 24
  hours, survive conflict checks and share a name hint or identifier. Names
  is an exploratory variant requiring two name hints instead, using the
  same cutoff as Hybrid. It was added after inspecting the first replay.
- All approaches seed with distinct sources and require every pair across
  merged groups to qualify. The embedding worker orders candidate edges by
  cosine; it cannot split existing groups in the hybrid modes.
- Use the symmetric E5 `query: ` prefix, 64-token cap, masked mean pooling,
  L2 normalization, CPU execution, four intra-op threads, batches of 16.
  Quantized scores can vary with platform and batching. Timing is three
  warm encodes of 400 repeated synthetic titles (not full composition).
  Peak RSS includes the Python runtime, model, input and working arrays.
- Pick cosine cutoffs on calibration, regression and dev only, from 0.750
  to 1.005 in 0.005 steps. Precision-first maximizes true pairs without
  adding false pairs on development data, preferring the lower cutoff on
  ties. Best-F1 maximizes pairwise F1, preferring the higher cutoff on ties.
  Neither is a probability. Evaluate final pair membership on paraphrases,
  events and multilingual separately. Earlier lexical/vocabulary work used
  the English fixtures, so these are **not** unseen data for those rules.
- The 40 multilingual test headlines are synthetic: ten events each have
  three reports in different languages plus one related distractor. For
  retrieval, rank every other-source headline (30 candidates per query),
  and count queries with at least one same-event report at ranks 1 and 1–3.
  This excludes the ten singleton queries. It measures candidate discovery,
  not top-three precision or the ability to abstain.

## Reference observations (Apple M2 Pro)

On this small multilingual fixture E5 retrieved another report at rank one
for 19/30 queries and within three for 30/30. The strict hybrid found no
correct multilingual pairs. At the development F1 cutoff (0.875) the hybrid
found 19 of 30 true pairs but also grouped 13 unrelated pairs, including an
outage and its recovery. The stricter Names variant found 11 with 11 false
pairs. These results favor evaluating **suggestions**, not automatic merging.
Re-run the harness for timings and the full comparison.

## Related reading (separate task)

`related.tsv` labels a shared subject, not a single event. Its 32 synthetic
headlines include eight subjects with three reports each and eight singleton
distractors. It is excluded from grouping calibration and evaluation. Compare
the reader's local suggestions against E5 cosine ranking, each limited to
three links, one per other source and story within seven days. The local
matcher can abstain; unthresholded E5 fills available slots. "E5 same slots"
limits E5 to the number of suggestions the local matcher made for each query,
including zero. This last comparison tests ranking, not abstention.

Results count directed on-topic links and queries with at least one such
link. In replay, count distinct unordered pairs instead, without inferring
accuracy. The worker receives relative publication times for this comparison.
With `STORYBENCH_REVIEW=1`, it also prints up to 20 local suggestion pairs.
