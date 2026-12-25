# Third-party notices

This application (qBittorrent Admin for fnOS) is an independent third-party
integration. It is not an official qBittorrent release. The admin UI, Go
gateway, fnOS integration and build scripts are licensed under the MIT License
in the project root.

## qBittorrent 5.3.1 (`qbittorrent-nox`)

- Component: `app/bin/qbittorrent-nox`, unmodified official Linux x86_64 build.
- Version: qBittorrent v5.3.1 (`org.opencontainers.image.version=5.3.1-1`).
- Origin: `qbittorrentofficial/qbittorrent-nox:latest-linux-amd64`, pulled
  2026-12-25 from Docker Hub, digest
  `sha256:73e661c89d1871ec134ce2d2bdcd139b15f8b5c071638815674cf167a2044`.
- Image source revision label:
  `715c012f24e53f8847c6c44d78146f8ebb35b181`.
- Upstream project and source: <https://github.com/qbittorrent/qBittorrent>
  (source for the image is <https://github.com/qbittorrent/docker-qbittorrent-nox>).
- SHA-256 of the bundled binary:
  `6a2acce31e35e574319603dc67f6fcbc55bad8aea8b6b68790147b8190dcaf38`.
- License: source is GPLv2 or later; upstream states that binary distributions
  are GPLv3 or later because they include GPLv3+ assets, with the OpenSSL
  linking exception. See `QBittorrent-COPYING.txt`, `GPL-2.0.txt` and
  `GPL-3.0.txt` in this directory. The binary was extracted from the official
  image without modification; the Qt plugins, shared libraries and ICU/CA data
  alongside it are redistributed unmodified as required at runtime.

## Bundled runtime (`app/bin/runtime/`)

The official image is based on Alpine Linux 3.24 and dynamically links
qBittorrent against the following components. Their unmodified shared
libraries, Qt plugins and data files are bundled so the official binary can
run on fnOS without installing system packages.

| Component | Version / role | License / source |
| --- | --- | --- |
| musl libc | dynamic loader `ld-musl-x86_64.so.1` | MIT, <https://musl.libc.org/> |
| Qt | 6.11.1: Qt6Core/Network/Sql/Xml/DBus, TLS, SQLite and network plugins | Qt open-source licenses (LGPLv3 / GPLv3), <https://www.qt.io/licensing/open-source-licensing> |
| libtorrent-rasterbar | 2.1.3 (linked into qbittorrent-nox) | BSD-3-Clause, <https://www.libtorrent.org/> |
| OpenSSL | 3.5.9 (`libssl`, `libcrypto`) | Apache-2.0, <https://www.openssl.org/source/license.html> |
| Boost | 1.92 | Boost Software License 1.0, <https://www.boost.org/LICENSE_1_0.txt> |
| ICU | 78.1 (`libicu*.so`, `icudt78l.dat`) | Unicode License, <https://icu.unicode.org/> |
| zlib / zstd / Brotli | compression | zlib / BSD-style, <https://zlib.net/>, <https://facebook.github.io/zstd/> |
| libcurl / c-ares / nghttp2 / libidn2 / libpsl | URL and DNS support for Qt Network | curl license and BSD/MIT-style licenses |
| GLib / GIO / libproxy / libdbus / libffi / PCRE2 / double-conversion / Duktape / libgcc / libstdc++ | Qt and network plugin dependencies | LGPLv2.1+, BSD/MIT-style, GPL linking exception or GPLv3 runtime library exception as applicable |
| CA certificates | `share/ca-certificates.crt` from Alpine `ca-certificates` | Mozilla Public License 2.0 (certificate data) |

`app/bin/runtime/` contains only files needed to execute the official binary.
Exact package versions and license texts for Alpine 3.24 are available from
<https://pkgs.alpinelinux.org/packages> and the corresponding upstream
projects. The official image is available from
<https://hub.docker.com/r/qbittorrentofficial/qbittorrent-nox>.

## @trimjs/web-app 0.7.0

- Component: `src/backend/web/vendor/trimapp.js` (unmodified browser ESM bundle)
- Source: <https://www.npmjs.com/package/@trimjs/web-app>
- Package metadata: `src/backend/web/vendor/trimapp.package.json`
- Purpose: fnOS host bridge / page config / directory picker auth flow.
- The npm package metadata available at the time of vendoring did not declare a
  license field. The file is redistributed unmodified here solely as the
  official client SDK required by the fnOS host environment.

## Go standard library

The gateway server is built with the Go standard library only (plus embedding
of the files under `src/backend/web`). See the Go distribution's BSD-style
license for details.
