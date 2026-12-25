# 배포 · 설정 · 연동 · 개발 가이드

Honbako를 GHCR 프리빌드 이미지 또는 소스 빌드로 배포하고, 환경변수·볼륨·Mihon 연동을 설정하는 상세 가이드입니다.

---

## 1. GHCR 프리빌드 이미지로 배포 (권장)

GitHub Actions(`.github/workflows/ci-cd.yml`)가 `main`/`master` 브랜치 푸시 및 `v*.*.*` 태그마다 멀티 아키텍처 이미지를 자동 빌드·푸시합니다.

- **이미지 주소**: `ghcr.io/ttukttakttukttak/honbako:latest`
- **지원 아키텍처**: `linux/amd64`, `linux/arm64`
- **태그 규칙**: `latest` (기본 브랜치), `main`, `v1.2.3` / `1.2` (SemVer 태그), `sha-<short>`

### 배포 절차
1. 저장소의 [`docker-compose-example.yaml`](../docker-compose-example.yaml)을 `docker-compose.yaml`로 복사합니다.
   ```bash
   cp docker-compose-example.yaml docker-compose.yaml
   ```
2. `docker-compose.yaml`의 볼륨 경로(`./data`, `./staging`, `./library`)를 서버/NAS 환경에 맞게 수정합니다.
3. 별도 `.env` 파일 없이 바로 컨테이너를 실행합니다.
   ```bash
   docker compose pull
   docker compose up -d
   ```

### 업데이트
```bash
docker compose pull
docker compose up -d
```

---

## 2. 소스에서 직접 빌드

`docker-compose.yaml`에서 `image:` 줄을 주석 처리하고 `build: .` 주석을 해제한 뒤 실행합니다.

```bash
docker compose up -d --build
```

또는 Docker CLI로 직접 빌드할 수 있습니다.

```bash
docker build -t honbako:local .
```

---

## 3. 볼륨 마운트

| 호스트 경로 (예시) | 컨테이너 경로 | 필수 | 설명 |
| --- | --- | :---: | --- |
| `./data` | `/app/data` | O | `app.db`, `hitomi_index.db`, `thumb_cache/`, `lrr_thumbs/` 저장 |
| `./staging` | `/mnt/staging` | O | 다운로드 완료 폴더 대기 및 광고 제거·ZIP 변환 대상 경로 |
| `./library` | `/mnt/library` | O | 최종 보관 ZIP 라이브러리 경로 (LANraragi/OPDS 제공 대상) |
| `./hitomi_data` | `/mnt/hitomi_data:ro` | 선택 | 기존 Hitomi Downloader 인덱스(`galleries*_pack.json` 등) 초기 부트스트랩용 |
| `./lrr_thumb` | `/mnt/lrr_thumb:ro` | 선택 | 기존 LANraragi 썸네일 폴더(`{arcid[:2]}/{arcid}.jpg`) 재사용 |

---

## 4. 환경변수 레퍼런스

대부분의 계정·시크릿·API 키·동시성 설정은 웹 UI에서 변경 가능하며 SQLite DB(`/app/data/app.db`)에 저장됩니다. 아래 환경변수는 컨테이너 레벨에서 기본값을 덮어쓸 때 사용합니다([`internal/config/config.go`](../internal/config/config.go)).

### 서버 · 런타임
| 변수명 | 기본값 | 설명 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8000` | HTTP 리스닝 주소 |
| `TZ` | `Asia/Seoul` | 컨테이너 타임존 (`Dockerfile` 기본값) |
| `GOMEMLIMIT` | `128MiB` | Go 런타임 소프트 메모리 제한 (`Dockerfile` 기본값) |
| `GOGC` | `50` | Go GC 트리거 비율 (`Dockerfile` 기본값) |

### 경로 설정
| 변수명 | 기본값 | 설명 |
| --- | --- | --- |
| `APP_DIR` | `/app` | 애플리케이션 루트 디렉터리 |
| `DATA_DIR` | `/app/data` | SQLite DB 및 캐시 루트 디렉터리 |
| `STAGING_DIR` | `/mnt/staging` | 다운로드 스테이징 디렉터리 |
| `LIBRARY_DIR` | `/mnt/library` | ZIP 라이브러리 디렉터리 |
| `HITOMI_DATA_DIR` | `/mnt/hitomi_data` | 초기 인덱스 부트스트랩 소스 디렉터리 |
| `LRR_THUMB_DIR` | `/mnt/lrr_thumb` | 기존 LANraragi 썸네일 읽기 전용 디렉터리 |
| `LRR_BACKUP_IMPORT_PATH` | `/app/data/lrr_backup.json` | 초기 기동 시 자동 임포트할 LRR 백업 JSON 경로 |
| `TAGS_KO_PATH` | `/app/app/data/tags_ko.json` | 한글 태그 사전 JSON 경로 |
| `STATIC_DIR` | `/app/app/static` | 프론트엔드 정적 리소스 디렉터리 |

### 동작 · 성능 설정
| 변수명 | 기본값 | 설명 |
| --- | --- | --- |
| `DEFAULT_LANGUAGE` | `korean` | 기본 검색 언어 |
| `INDEX_SYNC_INTERVAL_SECONDS` | `3600` | 로컬 인덱스 자동 증분 동기화 주기(초, 최소 `300`) |
| `DOWNLOAD_CONCURRENCY` | `6` | 갤러리당 이미지 동시 다운로드 수 (`1`~`16`) |
| `DOWNLOAD_GALLERY_WORKERS` | `2` | 동시 다운로드 갤러리 워커 수 (`1`~`6`) |
| `ZIP_WORKERS` | `8` | ZIP 압축 병렬 워커 수 (`1`~`16`) |
| `THUMB_CACHE_MAX_MB` | `500` | 원격 썸네일 디스크 캐시 최대 용량(MB) |

### 인증 · 보안 (선택)
| 변수명 | 기본값 | 설명 |
| --- | --- | --- |
| `ADMIN_ID` | *(비어 있음)* | 초기 관리자 계정 ID (미설정 시 웹 UI 첫 접속 화면에서 생성) |
| `ADMIN_PW` | *(비어 있음)* | 초기 관리자 비밀번호 |
| `AUTH_SECRET` | *(비어 있음)* | 세션 쿠키 서명 시크릿 (미설정 시 DB에 자동 생성·보관) |
| `LRR_API_KEY` | *(비어 있음)* | 지정 시 LANraragi/OPDS API Key를 환경변수로 고정 (웹 UI에서 변경 불가) |

### 업스트림 엔드포인트 (선택)
| 변수명 | 기본값 | 설명 |
| --- | --- | --- |
| `UPSTREAM_DOMAIN` | `ltn.gold-usergeneratedcontent.net` | 인덱스 · `gg.js` · B-Tree 도메인 |
| `UPSTREAM_TAG_INDEX_DOMAIN` | `tagindex.hitomi.la` | 태그 자동완성 인덱스 도메인 |
| `UPSTREAM_MEDIA_DOMAIN` | `gold-usergeneratedcontent.net` | 이미지/썸네일 CDN 기본 도메인 |
| `UPSTREAM_REFERER` | `https://hitomi.la/` | 업스트림 요청 Referer 헤더 |
| `UPSTREAM_SOURCE_BASE` | `https://hitomi.la` | 작품 원본 링크 베이스 URL |

---

## 5. 최초 설정 및 기존 데이터 마이그레이션

1. **초기 관리자 계정 생성**
   - `http://<SERVER_IP>:8530`으로 접속하면 **초기 관리자 계정 생성 화면**이 표시됩니다.
   - 아이디와 비밀번호를 입력하면 DB(`/app/data/app.db`)에 저장되고 즉시 앱이 시작됩니다.
2. **기존 LANraragi 백업 자동 임포트**
   - `lrr_archives`가 비어 있을 때 `/app/data/lrr_backup.json`이 존재하면 기동 시 자동으로 임포트합니다.
   - 기동 후에도 웹 UI **설정** 탭에서 백업 JSON을 업로드할 수 있습니다.
3. **기존 Hitomi 인덱스 부트스트랩**
   - `/mnt/hitomi_data`가 마운트되어 있고 `last_bootstrap_at`이 비어 있으면 기동 시 백그라운드에서 `hitomi_index.db`로 자동 임포트합니다.
4. **기존 LANraragi 썸네일 재사용**
   - `/mnt/lrr_thumb`를 읽기 전용으로 마운트하면 `{arcid[:2]}/{arcid}.jpg`를 그대로 재사용합니다.

---

## 6. 컨테이너 메모리 상한 설정 (선택)

`hitomi_index.db`(약 1.8 GB) 조회 시 리눅스 커널이 파일 페이지 캐시를 유지하여 `docker stats` 수치가 크게 보일 수 있습니다. Go 프로세스 자체 피크 메모리는 60 MiB 내외이므로, 커널 페이지 캐시 점유량을 억제하고 싶다면 `docker-compose.yaml`에 메모리 상한을 추가할 수 있습니다.

```yaml
services:
  honbako:
    image: ghcr.io/ttukttakttukttak/honbako:latest
    mem_limit: 192m
```

- 상한을 낮추면 커널이 해당 컨테이너의 오래된 페이지 캐시를 자동 회수합니다.
- 다만 DB 캐시 적중률이 떨어져 대용량 `LIKE` 검색 시 디스크 I/O가 증가할 수 있습니다.

---

## 7. Mihon 연동

### LANraragi 확장
- **Hostname**: `http://<SERVER_IP>:8530`
- **API Key**: 웹 UI **설정** 탭에서 확인·복사·재생성 (환경변수 `LRR_API_KEY` 미지정 시 DB에 저장됨)
- Keiyoushi `LANraragi` 확장의 `Authorization: Bearer <base64(LRR_API_KEY)>` 인증을 지원합니다.
- 읽기 진행률 양방향 동기화 및 `★ 즐겨찾기`(`CAT_FAVORITES`) 가상 카테고리를 제공합니다.

### OPDS 1.2 (PSE) 확장
- **URL**: `http://<SERVER_IP>:8530/api/opds` (또는 `/opds`)
- **인증**: API Key 또는 HTTP Basic Auth 필수 (**브라우저 세션 쿠키는 허용되지 않음**)
- OPDS 페이지 스트리밍(`/api/opds/{arcid}/page/{page_num}`) 시 서버 측에서 읽기 진행률을 자동 추정해 저장합니다.

자세한 인증 규칙 및 엔드포인트 목록은 [API 레퍼런스](api.md)를 참고하세요.

---

## 8. 로컬 개발 · 테스트 · 구문 검사

CGO(`go-sqlite3`) 빌드를 위해 C 컴파일러(`gcc`)와 Node.js가 필요합니다.

```bash
# 단위 테스트
CGO_ENABLED=1 go test -v ./...

# 정적 검사
CGO_ENABLED=1 go vet ./...

# 바이너리 빌드
CGO_ENABLED=1 go build -o honbako ./cmd/server

# 프론트엔드 JS 구문 검사
for f in app/static/js/*.js; do
  node --check "$f"
done
```
