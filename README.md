# Honbako

[![CI / CD](https://github.com/ttukttakttukttak/Honbako/actions/workflows/ci-cd.yml/badge.svg)](https://github.com/ttukttakttukttak/Honbako/actions/workflows/ci-cd.yml)
[![License: GPL-3.0](https://img.shields.io/badge/License-GPL--3.0-blue.svg)](LICENSE)

데스크톱 다운로더, 수동 ZIP 정리 스크립트, 별도 LANraragi 컨테이너를 **하나의 경량 Go Docker 웹 앱**으로 통합한 셀프호스팅 만화 뷰어 · 다운로더 · ZIP 이동기 · LANraragi/OPDS 서버입니다.  
[Pupil](https://codeberg.org/pupil/Pupil) 스타일 탐색·리더, **로컬 인덱스 DB(1시간 자동 갱신)**, **광고 제거/ZIP 압축/이동 파이프라인**, **Mihon `LANraragi` 확장 호환 API + OPDS 1.2 PSE**를 제공합니다.

---

## 핵심 기능

- **초경량 Go 단일 바이너리**: Go 1.27 + Alpine 3.25 멀티스테이지 빌드, SQLite 캐시 상한 및 유휴 시 OS 메모리 즉시 반환으로 NAS 상시 구동에 최적화
- **상세 검색 & 로컬 인덱스 DB**: msgpack 초기 부트스트랩 + 1시간 자동 증분 동기화, 한글 태그 사전, 개별 필드/제외 태그 필터 및 프리셋 DB 저장
- **LANraragi 호환 & OPDS 1.2 (PSE)**: 기존과 동일한 `arcid`(ZIP 앞 512KB SHA-1), `★ 즐겨찾기`(`CAT_FAVORITES`) 가상 카테고리, OPDS 페이지 스트리밍 진행률 자동 저장
- **로컬 ZIP 우선 보기 & 통합 백업 임포트**: 보유작은 원격 요청 없이 로컬 ZIP에서 즉시 서빙, Pupil JSON / Mihon `.tachibk` / LANraragi JSON 직접 임포트
- **광고 제거 · ZIP 이동 파이프라인 & 중복 탐지**: MD5 광고 이미지 제거 → 병렬 ZIP 압축 → 원자적 이동(`os.Rename`) 후 LRR 즉시 등록, 표지 SHA-512 중복 스캔
- **자체 인증 및 URL 라우팅**: PBKDF2-HMAC-SHA256(200,000회), HMAC-SHA256 서명 쿠키, IP별 실패 제한, SPA URL 라우터 및 새 탭 리더

---

## 빠른 시작 (Docker / GHCR)

별도 `.env` 파일이 필요 없습니다. 모든 계정·시크릿·API 키·설정은 SQLite DB(`./data/app.db`)에서 자동 생성·관리됩니다.

1. [`docker-compose-example.yaml`](docker-compose-example.yaml)을 `docker-compose.yaml`로 복사하고 볼륨 경로를 환경에 맞게 수정합니다.

   ```yaml
   services:
     honbako:
       image: ghcr.io/ttukttakttukttak/honbako:latest
       container_name: honbako
       restart: unless-stopped
       ports:
         - "8530:8000"
       environment:
         - TZ=Asia/Seoul
         - GOMEMLIMIT=128MiB
         - GOGC=50
       volumes:
         - ./data:/app/data
         - ./staging:/mnt/staging
         - ./library:/mnt/library
   ```

2. 컨테이너를 실행합니다 (`linux/amd64`, `linux/arm64` 멀티 아키텍처 지원).

   ```bash
   docker compose pull
   docker compose up -d
   ```

3. 브라우저에서 `http://<SERVER_IP>:8530`으로 접속해 **초기 관리자 계정**을 생성하면 바로 시작됩니다.

소스에서 직접 빌드하려면 `docker-compose.yaml`의 `image:` 줄을 주석 처리하고 `build: .`를 활성화한 뒤 실행하세요:

```bash
docker compose up -d --build
```

---

## Mihon 연동

- **LANraragi 확장**: Hostname `http://<SERVER_IP>:8530` / API Key는 웹 UI **설정** 탭에서 확인·복사
- **OPDS(PSE) 확장**: `http://<SERVER_IP>:8530/api/opds` (API Key 또는 Basic Auth 필수)

상세 설정은 [배포 및 연동 가이드](docs/deployment.md#7-mihon-연동)를 참고하세요.

---

## 상세 문서 (`/docs`)

| 문서 | 내용 |
| --- | --- |
| [docs/deployment.md](docs/deployment.md) | GHCR/소스 빌드 배포, 볼륨 마운트, 전체 환경변수, 데이터 마이그레이션, Mihon 연동, 메모리 상한 팁, 로컬 개발·테스트 |
| [docs/architecture.md](docs/architecture.md) | 시스템 아키텍처 다이어그램, 프로젝트 파일별 역할, 로컬 인덱스·ZIP 파이프라인·중복 검사·메모리 최적화 원리 |
| [docs/api.md](docs/api.md) | 웹 세션·LRR·OPDS 인증 방식 및 전체 HTTP API 엔드포인트 레퍼런스 |

---

## 라이선스

GPL-3.0 라이선스로 배포됩니다. 자세한 내용은 [LICENSE](LICENSE)와 제3자 고지([NOTICE](NOTICE))를 참고하세요.
