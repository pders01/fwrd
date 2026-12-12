# /// script
# requires-python = ">=3.13,<3.14"
# dependencies = ["numpy==2.3.5", "onnxruntime==1.23.2", "tokenizers==0.22.1"]
# ///
"""Standalone E5 experiment. Only --prepare reads from the network."""

import hashlib
import json
import os
from pathlib import Path
import resource
import subprocess
import sys
import time

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

CACHE = Path(".tools/storybench")
REV = "761b726dd34fb83930e26aab4e9ac3899aa1fa78"
FILES = {
    "onnx/model_quantized.onnx": "f80102d3f2a1229f387d3c81909990d8945513e347b0eab049f7de3c6f98c193",
    "tokenizer.json": "0b44a9d7b51c3c62626640cda0e2c2f70fdacdc25bbbd68038369d14ebdf4c39",
}
DEV = {"calibration", "regression", "dev"}
MODES = ("Base", "Vocab", "E5", "Hybrid", "Names")


def check_files(prepare):
    for name, digest in FILES.items():
        path = CACHE / Path(name).name
        if prepare and not path.exists():
            CACHE.mkdir(parents=True, exist_ok=True)
            url = f"https://huggingface.co/Xenova/multilingual-e5-small/resolve/{REV}/{name}"
            subprocess.run(
                ["curl", "-fsSL", "--remove-on-error", "-o", path, url], check=True
            )
        if not path.exists():
            sys.exit("Missing local model. Run --prepare first.")
        with path.open("rb") as f:
            if hashlib.file_digest(f, "sha256").hexdigest() != digest:
                sys.exit(f"Checksum mismatch: {path}")


class Encoder:
    def __init__(self):
        cfg = ort.SessionOptions()
        cfg.intra_op_num_threads = 4
        self.model = ort.InferenceSession(
            str(CACHE / "model_quantized.onnx"), cfg, providers=["CPUExecutionProvider"]
        )
        self.tok = Tokenizer.from_file(str(CACHE / "tokenizer.json"))
        self.tok.enable_truncation(max_length=64)
        self.tok.enable_padding(pad_id=self.tok.token_to_id("<pad>"), pad_token="<pad>")

    def encode(self, titles):
        # E5 symmetric tasks use query: on both sides. Pool non-padding
        # tokens and normalize, so the dot product is cosine similarity.
        batches = []
        for i in range(0, len(titles), 16):
            tokens = self.tok.encode_batch(
                ["query: " + t[:4096] for t in titles[i : i + 16]]
            )
            ids = np.array([t.ids for t in tokens], dtype=np.int64)
            mask = np.array([t.attention_mask for t in tokens], dtype=np.int64)
            (hidden,) = self.model.run(
                None,
                {
                    "input_ids": ids,
                    "attention_mask": mask,
                    "token_type_ids": np.zeros_like(ids),
                },
            )
            pooled = (hidden * mask[:, :, None].astype(np.float32)).sum(axis=1)
            pooled /= mask.sum(axis=1, keepdims=True)
            batches.append(pooled / np.linalg.norm(pooled, axis=1, keepdims=True))
        return np.concatenate(batches)


def pairs(groups):
    return {(i, j) for j, g in enumerate(groups) for i in range(j) if groups[i] == g}


class Edition:
    def __init__(self, data, embeddings):
        self.data = data
        self.name = data["Name"]
        self.gold = pairs(data["Labels"] or [])
        self.base = pairs(data["Base"] or [])
        self.vocab = pairs(data["Vocab"] or [])
        self.edges = {}
        if not data["Titles"]:
            return
        vectors = np.stack([embeddings[t] for t in data["Titles"]])
        sim = self.sim = vectors @ vectors.T
        for mode, field in [
            ("E5", "Eligible"),
            ("Hybrid", "Guarded"),
            ("Names", "Named"),
        ]:
            self.edges[mode] = sorted(
                (
                    (float(sim[i, j]), i, j)
                    for i, j in data[field] or []
                    if sim[i, j] >= 0.75
                ),
                key=lambda edge: -edge[0],
            )

    def predict(self, mode, cutoff):
        if mode == "Base":
            return self.base
        if mode == "Vocab":
            return self.vocab
        # Keep the vocabulary partition intact for the hybrid. New edges
        # must pass every cross-pair check, as in fwrd's ordinary matcher.
        sources = self.data["Sources"] or []
        groups = [{i} for i in range(len(sources))]
        initial = self.vocab if mode in ("Hybrid", "Names") else set()
        result = initial.copy()
        for i, j in sorted(result):
            groups[i].add(j)
            groups[j] = groups[i]
        eligible = set()
        for score, i, j in self.edges.get(mode, []):
            if score < cutoff:
                break
            eligible.add((i, j))
        for score, i, j in self.edges.get(mode, []):
            if score < cutoff:
                break
            if (
                groups[i] is groups[j]
                or not sources[i]
                or not sources[j]
                or sources[i] == sources[j]
            ):
                continue
            cross = {(min(a, b), max(a, b)) for a in groups[i] for b in groups[j]}
            if cross <= eligible:
                result.update(cross)
                merged = groups[i] | groups[j]
                for k in merged:
                    groups[k] = merged
        # No transitive bridges or split starting groups.
        assert initial <= result <= eligible | initial
        assert all(groups[i] is groups[j] for i, j in result)
        assert len(result) == sum(len(group) - 1 for group in groups) // 2
        return result


def metrics(editions, mode, cutoff):
    tp = fp = fn = 0
    for ed in editions:
        predicted = ed.predict(mode, cutoff)
        tp += len(predicted & ed.gold)
        fp += len(predicted - ed.gold)
        fn += len(ed.gold - predicted)
    return tp, fp, fn


def calibrate(editions, mode, strict):
    # Precision first: no new false pairs on development editions.
    allowed = metrics(editions, "Vocab", 0)[1] if mode == "Hybrid" else 0
    candidates = []
    for step in range(150, 202):
        cutoff = step / 200
        tp, fp, fn = metrics(editions, mode, cutoff)
        if strict and fp <= allowed:
            candidates.append((tp, -cutoff))
        if not strict:
            candidates.append((2 * tp / (2 * tp + fp + fn), cutoff))
    return max(candidates)[1] * (-1 if strict else 1)


def report(name, editions, cutoffs):
    for mode in MODES:
        tp, fp, fn = metrics(editions, mode, cutoffs.get(mode))
        precision = f"{tp / (tp + fp):.1%}" if tp + fp else "n/a"
        print(
            f"{name:15} {mode:7} TP {tp:2} FP {fp:2} FN {fn:2} P {precision:>6} R {tp / (tp + fn):6.1%}"
        )
        if name == "multilingual" and mode in cutoffs:
            for ed in editions:
                for i, j in sorted(ed.predict(mode, cutoffs[mode]) - ed.gold):
                    print(
                        "  false pair:", ed.data["Labels"][i], "/", ed.data["Labels"][j]
                    )


def retrieval(ed):
    # For each headline that has a translation, can we retrieve at least
    # one of the other reports? Include all distractors, no threshold.
    sim = ed.sim
    labels, sources = ed.data["Labels"], ed.data["Sources"]
    ranks = []
    for i, label in enumerate(labels):
        candidates = sorted(
            (j for j in range(len(labels)) if sources[j] != sources[i]),
            key=lambda j: -sim[i, j],
        )
        hits = [n for n, j in enumerate(candidates, 1) if labels[j] == label]
        if hits:
            ranks.append(min(hits))
    print(
        "Multilingual retrieval:",
        {k: sum(r <= k for r in ranks) for k in (1, 3)},
        "of",
        len(ranks),
    )


def further_reading(editions):
    # The related fixture labels subjects, NOT events. Compare bounded
    # suggestions separately from the event threshold sweep.
    for mode in ("Local", "E5", "E5 same slots"):
        total = correct = hits = possible = 0
        distinct = {}
        for ed in editions:
            d = ed.data
            for i, local in enumerate(d["Related"] or []):
                links = local or []
                if mode != "Local":
                    budget = 3 if mode == "E5" else len(links)
                    links = []
                    sources, groups = {d["Sources"][i]}, {d["Base"][i]}
                    for j in np.argsort(-ed.sim[i], kind="stable"):
                        if len(links) == budget:
                            break
                        source, group = d["Sources"][j], d["Base"][j]
                        if abs(d["Published"][i] - d["Published"][j]) > 7 * 86400:
                            continue
                        if source in sources or group in groups:
                            continue
                        sources.add(source)
                        groups.add(group)
                        links.append(j)

                total += len(links)
                if d["Labels"]:
                    label = d["Labels"][i]
                    n = sum(d["Labels"][j] == label for j in links)
                    correct += n
                    hits += n > 0
                    possible += d["Labels"].count(label) > 1
                else:
                    for j in links:
                        key = tuple(sorted((d["IDs"][i], d["IDs"][j])))
                        distinct[key] = (d["Titles"][i], d["Titles"][j])
        if possible:
            print(
                f"Related {mode}: {correct}/{total} on-topic links, {hits}/{possible} queries with a hit"
            )
        else:
            print(f"Related replay {mode}: {len(distinct)} distinct pairs")
            if mode == "Local" and os.getenv("STORYBENCH_REVIEW") == "1":
                for pair in list(distinct.values())[:20]:
                    print("  local:", ascii(tuple(t[:110] for t in pair)))


def replay(editions, cutoffs):
    # Count distinct pairs, not repeat appearances across consecutive days.
    for mode in MODES:
        seen = {}
        for ed in editions:
            ids, titles = ed.data["IDs"], ed.data["Titles"]
            for i, j in ed.predict(mode, cutoffs.get(mode)):
                seen[tuple(sorted((ids[i], ids[j])))] = (titles[i], titles[j])
        if mode == "Base":
            base = set(seen)
        print(
            f"Replay {mode}: {len(seen)} distinct pairs; +{len(seen.keys() - base)} -{len(base - seen.keys())}"
        )
        if os.getenv("STORYBENCH_REVIEW") == "1":
            for key in sorted(seen.keys() - base)[:25]:
                print("  review:", ascii(tuple(title[:150] for title in seen[key])))


def main():
    if sys.argv[1:] == ["--prepare"]:
        check_files(True)
        return
    check_files(False)
    data = json.load(sys.stdin)
    started = time.perf_counter()
    model = Encoder()
    print(f"Load: {time.perf_counter() - started:.3f}s")
    labeled = [d for d in data if d["Labels"]]
    sample = [t for d in labeled for t in d["Titles"]]
    batch = (sample * (400 // len(sample) + 1))[:400]
    model.encode(batch[:16])
    times = []
    for _ in range(3):
        started = time.perf_counter()
        vectors = model.encode(batch)
        times.append(time.perf_counter() - started)
    assert vectors.shape == (400, 384) and np.allclose(
        np.linalg.norm(vectors, axis=1), 1
    )
    print("400 titles (warm, s):", [round(t, 3) for t in times])
    # Encode each labeled corpus separately so dynamic quantization cannot
    # depend on subscription data or mix development and test batches.
    fixtures = [
        Edition(d, dict(zip(d["Titles"], model.encode(d["Titles"]), strict=True)))
        for d in labeled
    ]
    dev = [e for e in fixtures if e.name in DEV]
    test = [e for e in fixtures if e.name not in DEV and e.name != "related"]
    further_reading([e for e in fixtures if e.name == "related"])
    retrieval(next(ed for ed in test if ed.name == "multilingual"))
    thresholds = []
    for strict in (True, False):
        cutoffs = {mode: calibrate(dev, mode, strict) for mode in ("E5", "Hybrid")}
        cutoffs["Names"] = cutoffs["Hybrid"]  # exploratory, no separate tuning
        thresholds.append(cutoffs)
        print(
            "Development cutoffs:", "precision first" if strict else "best F1", cutoffs
        )
        report("development", dev, cutoffs)
        for ed in test:
            report(ed.name, [ed], cutoffs)
        report("test combined", test, cutoffs)
    live = [d for d in data if not d["Labels"]]
    if live:
        titles = list(dict.fromkeys(t for d in live for t in d["Titles"] or []))
        started = time.perf_counter()
        embeddings = (
            dict(zip(titles, model.encode(titles), strict=True)) if titles else {}
        )
        print(
            f"Replay encoding: {len(titles)} distinct titles in {time.perf_counter() - started:.3f}s"
        )
        editions = [Edition(d, embeddings) for d in live]
        further_reading(editions)
        for cutoffs in thresholds:
            print("Replay cutoffs:", cutoffs)
            replay(editions, cutoffs)
    peak = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    print(
        f"Worker peak RSS: {peak / (1048576 if sys.platform == 'darwin' else 1024):.1f} MiB"
    )


if __name__ == "__main__":
    main()
