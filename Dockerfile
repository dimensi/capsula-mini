FROM debian:sid-slim@sha256:40de50ee520dad8e29b19eaed883976b79ec3af4c9d69aaf0425b24db32df6df
RUN apt-get update && apt-get install -y --no-install-recommends python3 kmod zstd mtd-utils openssh-client ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /src
ENTRYPOINT ["bash","scripts/image.sh"]
