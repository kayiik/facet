# Synthetic motion fixture

`generate.py` creates the test model and animation clips from scratch. The
fixture uses no footage, scan, stock or marketplace assets. Its license, units,
joint names and clip bounds are recorded in `manifest.json`.

Regenerate from the repository root with
`python3 fixtures/human-motion/generate.py`. The scene inspection and motion
tests use these files to check clip selection, asset integrity and transforms.
