#!/bin/sh
# #132 browser proof: released camera refusal first, then candidate flow.
set -eu
cd /work

FACET_APP_SCENE_PLAYER=/opt/recipes/scene-player@0.2.0 \
  npx playwright test tests/app/scene3d-review.spec.mjs \
  -g "released scene-player" --reporter=list

FACET_APP_SCENE_PLAYER=/opt/recipes/scene-player@0.3.0 \
  npx playwright test tests/app/scene3d-review.spec.mjs \
  -g "candidate scene-player" --reporter=list
