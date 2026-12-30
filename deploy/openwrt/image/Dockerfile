# The pinned OpenWrt ImageBuilder for the GL.iNet GL-MT2500 (mediatek/filogic). `aldaba image` passes the
# arguments.
#
# It exists for x86_64 only, and Docker emulates that on other processors. The 540 MB download is a stage
# of its own, so Docker keeps it when something else here changes.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim AS download
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && rm -rf /var/lib/apt/lists/*
ARG OPENWRT_VERSION
ARG IMAGEBUILDER_SHA256
# OpenWrt's servers can slow down to a crawl. Under 500 KB/s for 20 seconds, the download continues from the
# other address. The checksum decides, so it does not matter who served which part.
RUN test -n "$OPENWRT_VERSION" && test -n "$IMAGEBUILDER_SHA256" \
  && file="${OPENWRT_VERSION}/targets/mediatek/filogic/openwrt-imagebuilder-${OPENWRT_VERSION}-mediatek-filogic.Linux-x86_64.tar.zst" \
  && for attempt in 1 2 3 4 5 6 7 8 9 10; do \
    for site in https://downloads.openwrt.org https://ftp.halifax.rwth-aachen.de/openwrt; do \
      curl -fsSL -C - --connect-timeout 20 --speed-limit 500000 --speed-time 20 -o /ib.tar.zst "$site/releases/$file" && break 2; \
    done; \
  done \
  && echo "${IMAGEBUILDER_SHA256}  /ib.tar.zst" | sha256sum -c -

FROM --platform=linux/amd64 debian:bookworm-slim
RUN apt-get update \
  && apt-get install -y --no-install-recommends \
    build-essential ca-certificates curl file gawk gettext libncurses-dev python3 python3-setuptools rsync unzip wget xz-utils zstd \
  && rm -rf /var/lib/apt/lists/* \
  && useradd -m builder
COPY --from=download /ib.tar.zst /tmp/ib.tar.zst
RUN mkdir /imagebuilder && tar --zstd -xf /tmp/ib.tar.zst -C /imagebuilder --strip-components=1 \
  && rm /tmp/ib.tar.zst && chown -R builder:builder /imagebuilder
USER builder
WORKDIR /imagebuilder
