# 아키텍처 및 동작 원리

Honbako의 전체 시스템 구성, 프로젝트 파일 역할, 핵심 파이프라인 동작 원리 및 메모리 최적화 전략을 정리한 문서입니다.

---

## 1. 전체 시스템 아키텍처

```mermaid
---
config:
  flowchart:
    padding: 20
    wrappingWidth: 320
  themeVariables:
    fontFamily: "'Malgun Gothic', 'Apple SD Gothic Neo', 'Noto Sans KR', sans-serif"
    fontSize: "13px"
---
flowchart LR
    Browser["브라우저 (PC / 모바일)<br/>ES Modules SPA<br/>(app/static/js/) + URL 라우터"]
    Mihon["Mihon 앱<br/>(LANraragi 확장 / OPDS)"]

    subgraph Docker["honbako 컨테이너 (Go 1.27 / Alpine 3.25 · 8530:8000)"]
        API["cmd/server + internal/server/*<br/>auth · hitomi · library · opds<br/>downloads · favorites · settings"]
        Auth["internal/auth<br/>세션 쿠키 · Base64 Bearer · Basic"]
        Hitomi["internal/hitomi<br/>gg.js · nozomi · B-Tree<br/>로컬 인덱스 + 1h 자동 동기화"]
        LRR["internal/lrr<br/>512KB SHA-1 ID · ZIP 스트리밍<br/>OPDS(PSE) · 백업 파서"]
        DL["internal/downloader<br/>고루틴 워커 풀 &<br/>32KB 스트리밍 다운로더"]
        PKG["internal/packager<br/>광고 제거 · 병렬 ZIP 압축<br/>원자적 이동"]
        Lib["internal/library<br/>보유작 {ID} 인덱스"]
        DB["internal/db + internal/mem<br/>app.db (SQLite WAL)<br/>유휴 OS 메모리 반환"]
    end

    Data["./data → /app/data<br/>(app.db, hitomi_index.db,<br/>thumb_cache, lrr_thumbs)"]
    HData["(선택) ./hitomi_data<br/>→ /mnt/hitomi_data (ro)"]
    LRRThumb["(선택) ./lrr_thumb<br/>→ /mnt/lrr_thumb (ro)"]
    Staging["./staging → /mnt/staging"]
    Library["./library → /mnt/library"]

    subgraph External["업스트림 CDN (HTTPS)"]
        CDN["인덱스 · B-Tree · 이미지 프록시"]
    end

    Browser <-->|"HTTP / Cookie"| API
    Mihon <-->|"Bearer base64(API Key) / OPDS"| API
    API --> Auth
    API --> Hitomi
    API --> LRR
    API --> DL
    API --> PKG
    API --> Lib
    PKG -->|"즉시 등록"| LRR
    Hitomi <-->|"HTTPS"| CDN
    HData -.->|"초기 부트스트랩"| Hitomi
    LRRThumb -.->|"기존 썸네일 재사용"| LRR
    DB <--> Data
    Hitomi <--> Data
    DL --> Staging
    PKG --> Staging
    PKG -->|"os.Rename()"| Library
    LRR <-->|"ZIP 페이지 스트리밍"| Library
```

---

## 2. 프로젝트 구조 및 파일별 역할

### 루트 설정 · 빌드 · CI/CD
| 경로 | 역할 |
| --- | --- |
| `Dockerfile` | Go 1.27 빌드 스테이지와 Alpine 3.25 런타임 멀티스테이지 이미지 정의 (`GOMEMLIMIT`, `GOGC`, 정적/사전 파일 복사) |
| `docker-compose-example.yaml` | GHCR 이미지(`ghcr.io/ttukttakttukttak/honbako:latest`) 및 상대 경로(`./data`, `./staging`, `./library`) 기반 배포 예시 |
| `docker-compose.yaml` | (로컬 전용, `.gitignore` 제외) `docker-compose-example.yaml`을 복사해 환경에 맞게 수정해 사용 |
| `.github/workflows/ci-cd.yml` | 통합 CI/CD 파이프라인: `test`(Go vet/test/build + JS 문법 검사) 통과 후 네이티브 `amd64`/`arm64` Docker 이미지 빌드 및 GHCR 자동 푸시 |
| `go.mod` / `go.sum` | Go 모듈 선언 및 외부 의존성(`go-sqlite3`, `msgpack`, `x/crypto`, `x/text`) 관리 |
| `README.md` | 프로젝트 개요, 빠른 시작, 문서 목차 |
| `docs/` | 상세 문서 (`architecture.md`, `deployment.md`, `api.md`) |

### 서버 진입점 (`cmd/`)
| 경로 | 역할 |
| --- | --- |
| `cmd/server/main.go` | 애플리케이션 시작점. DB·로컬 인덱스·한글 태그 사전 초기화, 라이브러리 스캔, 백그라운드 동기화 및 다운로드 워커 시작, HTTP 서버 구동 및 Graceful Shutdown 처리 |

### Go 백엔드 핵심 패키지 (`internal/`)
| 경로 | 역할 |
| --- | --- |
| `internal/config/config.go` | 경로, 포트, 워커 수, 캐시 용량, 동기화 주기 등 환경변수 로드 및 기본값 관리 |
| `internal/db/db.go` | `app.db` SQLite(WAL) 스키마 관리, 계정(PBKDF2-HMAC-SHA256)·설정·즐겨찾기·프리셋·열람 기록·광고 해시·LRR 테이블 CRUD |
| `internal/auth/auth.go` | HMAC-SHA256 세션 쿠키(`hv_session`), IP별 로그인 실패 제한, LANraragi(Bearer/Basic/`?key=`) 및 OPDS 인증 검증 |
| `internal/mem/mem.go` | `runtime.GC()` + `debug.FreeOSMemory()` 유휴 메모리 OS 반환 및 `/proc/self/status` 기반 RSS/HWM 메모리 조회 |
| `internal/library/library.go` | `/mnt/library` 내 ZIP·폴더 스캔, 파일명 `{ID}` 추출 및 보유 여부 고속 인덱스 관리 |
| `internal/hitomi/hitomi.go` | `gg.js` 파싱, `[]int32` Nozomi 디코딩, B-Tree 원격 검색, 태그 자동완성, 한글 태그 사전 로드, 이미지 프록시·썸네일 캐시·스트리밍 다운로드 |
| `internal/hitomi/index.go` | `hitomi_index.db` 로컬 SQLite 인덱스 관리, msgpack 초기 부트스트랩, 1시간 주기 증분 동기화 및 로컬 상세 검색 쿼리 |
| `internal/lrr/lrr.go` | LANraragi 호환 512KB SHA-1 `arcid` 계산, ZIP 페이지 자연 정렬·스트리밍, 썸네일 생성·재사용, 백업 임포트/내보내기, 라이브러리 동기화, 표지 SHA-512 중복 스캐너 |
| `internal/lrr/backup.go` | Pupil JSON, Mihon `.tachibk`(gzip + protobuf), LANraragi JSON 통합 즐겨찾기 백업 파서 |
| `internal/lrr/opds.go` | OPDS 1.2 + PSE XML 피드 및 OpenSearch XML 빌더 |
| `internal/downloader/downloader.go` | 비동기 다운로드 큐, 갤러리/이미지 병렬 워커 풀, 작업 취소 제어 및 유휴 시 메모리 반환 |
| `internal/packager/packager.go` | 스테이징 폴더 조회·삭제, MD5 광고 이미지 제거, 병렬 ZIP 압축, 파일명 정규화 및 원자적 이동(`os.Rename`) 후 LRR 즉시 등록 |
| `internal/server/server.go` | HTTP 라우터 등록, `/static/` 정적 파일 및 SPA 라우팅 서빙, 공통 JSON 응답 유틸 |
| `internal/server/auth_settings.go` | 로그인·로그아웃·초기 계정 생성, 설정·광고 해시·표지 중복 검사·메모리 상태 API 핸들러 |
| `internal/server/hitomi_handlers.go` | 작품 검색, 상세 정보, 태그 자동완성, 이미지 프록시, 로컬 인덱스 상태·수동 동기화 API 핸들러 |
| `internal/server/downloads_handlers.go` | 다운로드 큐 등록·취소, 스테이징 파일/이미지 검사, ZIP 압축·이동 작업 API 핸들러 |
| `internal/server/favorites_handlers.go` | 즐겨찾기, 즐겨찾기 태그, 나중에 보기, 열람 기록, 통합 백업 임포트 API 핸들러 |
| `internal/server/library_opds_handlers.go` | LANraragi 호환 API, LRR 관리 API, OPDS 1.2(PSE) 피드 및 페이지 스트리밍 핸들러 |

### 프론트엔드 · 정적 리소스 (`app/`) 및 런타임 데이터 (`data/`)
| 경로 | 역할 |
| --- | --- |
| `app/static/` | 브라우저 웹 UI (HTML, CSS, ES Modules 기반 SPA 스크립트 및 URL 라우터) |
| `app/data/tags_ko.json` | 영문 태그를 한글로 표시·검색하기 위한 태그 번역 사전 |
| `data/app.db` | 런타임 생성 SQLite DB (계정, 설정, 즐겨찾기, 프리셋, 열람 기록, 광고 해시, LRR 아카이브 메타데이터) |
| `data/hitomi_index.db` | 런타임 생성 로컬 작품 검색 인덱스 DB |
| `data/thumb_cache/`, `data/lrr_thumbs/` | 원격 썸네일 및 로컬 ZIP 썸네일 디스크 캐시 |

---

## 3. 핵심 동작 원리

### 3.1 로컬 Hitomi 인덱스 DB & 1시간 자동 갱신 (`internal/hitomi/index.go`)
- 사용자/LRR DB(`app.db`)와 분리된 `/app/data/hitomi_index.db`에 메타데이터를 저장해 대량 임포트나 동기화 중에도 일반 조회가 블로킹되지 않습니다.
- 컨테이너 시작 시 `last_bootstrap_at`이 비어 있으면 `/mnt/hitomi_data`의 `galleries*_pack.json`(msgpack), `.hds_runtime/hitomi_recent_pack.json`, `galleries*_forbidden.json`(JSON)을 청크 커밋으로 임포트합니다.
- `INDEX_SYNC_INTERVAL_SECONDS`(기본 `3600`초)마다 정각 기준으로 정렬해 실행되며, `index-korean.nozomi`와 `index-all.nozomi`에서 로컬 `MAX(id)`보다 큰 신규 품번만 추려 병렬 수집합니다.
- 완료 직후 `PRAGMA shrink_memory`와 GC로 메모리를 OS에 반환합니다.
- 로컬 DB가 아직 구축되지 않았을 때는 `.nozomi` + B-Tree 원격 검색으로 자동 폴백합니다.

### 3.2 로컬 ZIP 우선 보기 · 즐겨찾기 · 통합 백업 파서 (`internal/lrr/backup.go`)
- 홈 검색 및 즐겨찾기에서 **이미 보유 중인 작품**은 원격 서버를 거치지 않고 로컬 다운로드 ZIP에서 표지·메타데이터·미리보기·리더를 바로 제공합니다.
- 즐겨찾기 백업 임포트는 아래 형식을 변환 없이 직접 파싱합니다.
  - **Pupil JSON** (`pupil-backup.json`)
  - **Mihon 백업** (`.tachibk`, gzip + protobuf, 카테고리 선택 지원)
  - **LANraragi 백업** (`backup.json`, 카테고리 선택 지원)

### 3.3 광고 제거 · ZIP 압축 · 리네임 · 원자적 이동 (`internal/packager/packager.go`)
1. `skip_duplicates` 활성 시 이미 보유 중인 품번은 스킵합니다.
2. 스테이징 폴더 내부에 별도 메타데이터(`.json` 등) 파일을 만들지 않고 이미지만 유지합니다.
3. SQLite `ad_hashes`에 사용자가 등록한 MD5와 일치하는 파일을 삭제합니다(기본값 비어 있음 — 설정 탭 또는 스테이징 페이지 검사 모달에서 등록).
4. 남은 파일 수 `N` 계산 → `p{N:04d} {folder}.zip` → 정규식 `\((\d{4,})\)\.zip$`로 `{{{id}}} p{N:04d} {title}.zip` 변환합니다.
5. `ZIP_WORKERS`(기본 8) 워커로 `/mnt/library/.tmp_{uuid}.zip` 생성(`Deflate`, 내부 경로 `{folder}/{file}`)합니다.
6. `os.Rename()`으로 최종 위치에 원자적 배치 → 원본 스테이징 폴더 삭제 → `RegisterMovedZipInLRR()`로 `lrr_archives` 즉시 등록 및 썸네일 캐시를 생성합니다.

### 3.4 표지(첫 이미지) SHA-512 중복 검사 (`internal/lrr/lrr.go`)
- 품번이 다른 재업/중복 ZIP도 탐지할 수 있도록 각 ZIP의 첫 이미지(자연 정렬)에 대한 SHA-512 해시를 백그라운드 증분 스캔으로 `lrr_archives.first_image_sha512`에 기록합니다.
- 설정 탭에서 중복 후보의 썸네일을 비교·삭제할 수 있으며, 스테이징 이동 전에도 자동 중복 차단을 지원합니다.

### 3.5 메모리 최적화 및 OS 페이지 캐시 특성 (`internal/mem/mem.go`, `Dockerfile`)
- 컨테이너 기본 환경변수 `GOMEMLIMIT=128MiB`, `GOGC=50`을 적용합니다.
- SQLite 연결은 `MaxOpenConns(1)`, `cache_size=-2000`(`app.db`) / `-4000`(`hitomi_index.db`), `mmap_size=0`, `temp_store=FILE`로 유저 공간 캐시 비대화를 방지합니다.
- Nozomi 갤러리 ID 목록은 `[]int32`로 보관하고, 대형 태그 결과(`index-all.nozomi` 등)는 `noCache=true`로 인메모리 캐시에 남기지 않습니다.
- 인덱스 동기화·다운로드 완료·ZIP 이동 완료 시 `mem.ReleaseMemory()`(`runtime.GC()` + `debug.FreeOSMemory()`)로 미사용 힙 페이지를 OS에 즉시 반환합니다.

> **참고 (Docker 메모리 표시 수치와 Linux 페이지 캐시)**
>
> Go 프로세스 자체 RSS는 유휴 시 약 20~30 MiB 수준이지만, 1.8 GB 규모의 `hitomi_index.db`를 조회할 때 리눅스 커널이 VFS 레벨에서 디스크 읽기 결과를 **OS 페이지 캐시**(`active_file`)에 보관합니다.
>
> cgroup v1 환경(예: 일부 NAS의 `docker stats`)에서는 `active_file` 페이지 캐시가 컨테이너 사용량에 합산되어 수백 MiB로 보일 수 있습니다. 이는 다른 서비스가 메모리를 필요로 할 때 커널이 즉시 회수 가능한 캐시이며, 표시 수치나 캐시 점유량을 줄이고 싶다면 Compose에 `mem_limit`을 지정할 수 있습니다([배포 가이드](deployment.md#6-컨테이너-메모리-상한-설정-선택)).
