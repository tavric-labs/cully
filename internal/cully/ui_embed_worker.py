# Cully embeddings: text to vectors with fastembed (ONNX, CPU), on this machine.
# `embed.py --warmup` loads (and so downloads) the model once. Without it, the script serves requests: one JSON
# line per request on stdin ({"texts": [...]}), one JSON line per answer on stdout ({"vectors": [[...]]} or
# {"error": "..."}). Nothing leaves the machine.
import json
import os
import sys

from fastembed import TextEmbedding

name = os.environ.get("CULLY_EMBED_MODEL_NAME", "BAAI/bge-small-en-v1.5")
cache = os.environ.get("CULLY_EMBED_CACHE") or None
threads = int(os.environ.get("CULLY_EMBED_THREADS", "2"))
model = TextEmbedding(model_name=name, cache_dir=cache, threads=threads)

if "--warmup" in sys.argv:
    list(model.embed(["warm up"]))
    print("ready", flush=True)
    sys.exit(0)

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        texts = json.loads(line)["texts"]
        vectors = [[float(x) for x in v] for v in model.embed(texts)]
        print(json.dumps({"vectors": vectors}), flush=True)
    except Exception as e:  # keep serving after a bad request
        print(json.dumps({"error": str(e)[:200]}), flush=True)
