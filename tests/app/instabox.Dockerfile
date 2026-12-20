# Job-local image for the #132 3D review browser proof. Built by the shared
# InstaBox compose launcher from tracked HEAD files only; no host mounts,
# fixed names or published ports.
FROM golang:1.26.6-bookworm AS build

RUN apt-get update \
 && apt-get install -y --no-install-recommends python3 \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

RUN CGO_ENABLED=0 go build -trimpath -o /out/bin/facet ./cmd/facet \
 && CGO_ENABLED=0 go build -trimpath -o /out/bin/facet-app ./cmd/facet-app \
 && python3 scripts/fetch-compa-kernel.py --out /out

# Recipes PR #18 candidate and the released 0.2.0 pack, both pinned to the
# exact recipe commit and verified by the index/installed archive SHA-256.
ARG RECIPES_COMMIT=a4543c267fe9632ee3056a70718bcff321d7cfc9
RUN mkdir -p /out/recipes/scene-player@0.2.0 /out/recipes/scene-player@0.3.0 \
 && curl -fsSL "https://raw.githubusercontent.com/kayiik/facet-recipes/${RECIPES_COMMIT}/dist/scene-player-0.2.0.zip" -o /tmp/scene-player-0.2.0.zip \
 && echo "8f057616d610975e314003eb836c4a44ed8c78609a5de3821a3f4b04f3d4cba3  /tmp/scene-player-0.2.0.zip" | sha256sum -c - \
 && python3 -m zipfile -e /tmp/scene-player-0.2.0.zip /out/recipes/scene-player@0.2.0 \
 && curl -fsSL "https://raw.githubusercontent.com/kayiik/facet-recipes/${RECIPES_COMMIT}/dist/scene-player-0.3.0.zip" -o /tmp/scene-player-0.3.0.zip \
 && echo "ea34a9ad5bccee5a8ab5062d168e5c4007ac30c5ca972c62b69aa321f29e8484  /tmp/scene-player-0.3.0.zip" | sha256sum -c - \
 && python3 -m zipfile -e /tmp/scene-player-0.3.0.zip /out/recipes/scene-player@0.3.0

FROM node:24.24.0-bookworm-slim

ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright

RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /work
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
RUN npx playwright install --with-deps chromium --only-shell \
 && rm -rf /var/lib/apt/lists/*

COPY playwright.config.mjs ./
COPY tests/app tests/app
COPY fixtures/human-motion fixtures/human-motion

COPY --from=build /out/bin /opt/facet/bin
COPY --from=build /out/kernel /opt/facet/kernel
COPY --from=build /out/recipes /opt/recipes

# A development/runtime layout beside the built binaries: the App's facet
# resolves node, ffmpeg/ffprobe and the browser from <runtime>/dependencies,
# and the same browser is what Playwright drives.
RUN mkdir -p /opt/facet/dependencies/node/bin /opt/facet/dependencies/ffmpeg/bin \
 && ln -s /usr/local/bin/node /opt/facet/dependencies/node/bin/node \
 && ln -s /usr/bin/ffmpeg /opt/facet/dependencies/ffmpeg/bin/ffmpeg \
 && ln -s /usr/bin/ffprobe /opt/facet/dependencies/ffmpeg/bin/ffprobe \
 && browser="$(ls -d /ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell | head -n 1)" \
 && test -x "$browser" \
 && ln -s "$(dirname "$browser")" /opt/facet/dependencies/browser \
 && chmod 755 /opt/facet/bin/facet /opt/facet/bin/facet-app /opt/facet/kernel/compa-kernel

ENV FACET_APP_BINARY=/opt/facet/bin/facet-app \
    FACET_APP_FACET=/opt/facet/bin/facet \
    FACET_APP_KERNEL=/opt/facet/kernel/compa-kernel

CMD ["sh", "tests/app/instabox-run.sh"]
