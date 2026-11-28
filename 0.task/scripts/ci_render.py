"""CI `render` check: render every chart of the app of apps the way Argo CD does
(argorender.walk) and write the result for the other checks.

Output, under the directory given as argv[1] (default `rendered/`):
  <chart path with / -> _>.yaml   all the manifests of that chart
  images.txt                       every container image, sorted, unique
Exits 1 if any chart fails to render (a `required`/`fail` of weebo-base included).
Upstream charts (repoURL outside this repo) are not rendered yet: phase 3 of todo/ci.md.
"""
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from argorender import walk  # noqa: E402


def images(doc):
    """Yield the images of every container/initContainer found anywhere in a manifest."""
    if isinstance(doc, dict):
        for key in ("containers", "initContainers", "ephemeralContainers"):
            for c in doc.get(key) or []:
                if isinstance(c, dict) and isinstance(c.get("image"), str):
                    yield c["image"]
        for v in doc.values():
            yield from images(v)
    elif isinstance(doc, list):
        for v in doc:
            yield from images(v)


def main():
    out = Path(sys.argv[1] if len(sys.argv) > 1 else "rendered")
    out.mkdir(parents=True, exist_ok=True)
    errors, imgs, count = [], set(), 0
    for r in walk():
        if r.live is None:
            errors.append(f"{r.chart}: {r.err}")
            print(f"::error title=render {r.chart}::{r.err}")
            continue
        count += 1
        # JSON is valid YAML: kubeconform and pluto read it as is.
        (out / (r.chart.replace("/", "_") + ".yaml")).write_text(
            "".join("---\n" + json.dumps(d) + "\n" for d in r.live))
        imgs.update(images(r.live))
    (out / "images.txt").write_text("".join(i + "\n" for i in sorted(imgs)))
    print(f"{count} charts rendered, {len(errors)} failed, {len(imgs)} images")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
