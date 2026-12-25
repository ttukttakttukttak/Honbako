# HTTP API 및 인증 레퍼런스

Honbako 백엔드([`internal/server/server.go`](../internal/server/server.go))의 인증 방식과 전체 HTTP API 엔드포인트 목록입니다.

---

## 1. 인증 방식

API는 엔드포인트 성격에 따라 3가지 인증 미들웨어로 보호됩니다.

| 표기 | 미들웨어 | 허용되는 인증 수단 |
| --- | --- | --- |
| **공개** | 없음 | 인증 불필요 |
| **웹 세션** | `requireUser` | `hv_session` 쿠키(HMAC-SHA256 서명, `HttpOnly`, `SameSite=Lax`, 유효기간 30일) |
| **LRR** | `requireLRRAuth` | 웹 세션 쿠키 / `Authorization: Bearer <base64(LRR_API_KEY)>` / `Authorization: Bearer <LRR_API_KEY>` / HTTP Basic Auth(`user:pass` 또는 `:LRR_API_KEY`) / `?key=<LRR_API_KEY>` |
| **OPDS** | `requireOPDSAuth` | `Authorization: Bearer` (Base64·Raw) / HTTP Basic Auth / `?key=<LRR_API_KEY>` (**웹 세션 쿠키 미허용**) |

- 웹 로그인 비밀번호는 **PBKDF2-HMAC-SHA256**(200,000회)로 해싱해 저장됩니다.
- IP별 로그인 실패 제한: **5분 내 10회 실패** 시 일시 차단됩니다.

---

## 2. 엔드포인트 목록

### 헬스체크 · 시스템 · 설정 · 광고 해시
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/health` | 공개 | 컨테이너 헬스체크 (`{"status":"ok"}`) |
| `GET` | `/api/stats` | 웹 세션 | 메모리(RSS/HWM) 및 통계 정보 조회 |
| `POST` | `/api/system/gc` | 웹 세션 | 수동 GC 및 OS 메모리 반환 실행 |
| `GET` | `/api/settings` | 웹 세션 | 전체 앱 설정 조회 (`lanraragi_api_key`는 마스킹) |
| `PUT` | `/api/settings` | 웹 세션 | 앱 설정 업데이트 |
| `GET` | `/api/ad-hashes` | 웹 세션 | 등록된 광고 이미지 MD5 해시 목록 조회 |
| `POST` | `/api/ad-hashes` | 웹 세션 | 광고 이미지 MD5 해시 직접 등록 |
| `POST` | `/api/ad-hashes/upload` | 웹 세션 | 이미지 파일 업로드로 MD5 계산 및 등록 |
| `DELETE` | `/api/ad-hashes/{md5}` | 웹 세션 | 광고 해시 삭제 |

### 웹 인증
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `POST` | `/api/auth/setup` | 공개 | 최초 관리자 계정 생성 (계정이 없을 때만 동작) |
| `POST` | `/api/auth/login` | 공개 | 로그인 및 `hv_session` 쿠키 발급 |
| `POST` | `/api/auth/logout` | 공개 | 로그아웃 및 세션 만료 |
| `GET` | `/api/auth/me` | 공개 | 현재 로그인 상태 및 초기 설정 필요 여부 확인 |
| `POST` | `/api/auth/password` | 웹 세션 | 현재 비밀번호 확인 후 비밀번호 변경 |

### Hitomi 탐색 · 로컬 인덱스 · 프리셋 · 이미지 프록시
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/api/hitomi/index/status` | 웹 세션 | 로컬 인덱스 DB 상태·건수·ID 범위 조회 |
| `POST` | `/api/hitomi/index/sync` | 웹 세션 | 로컬 인덱스 수동 증분 동기화 또는 재부트스트랩 |
| `GET` | `/api/hitomi/search` | 웹 세션 | 작품 검색 (로컬 DB 우선, 미구축 시 원격 폴백) |
| `GET` | `/api/hitomi/gallery/{gallery_id}` | 웹 세션 | 작품 상세 메타데이터 및 파일 목록 조회 |
| `GET` | `/api/hitomi/suggest` | 웹 세션 | 태그/작가/시리즈/캐릭터 자동완성 |
| `GET` | `/api/hitomi/tags/ko` | 웹 세션 | 한글 태그 사전 조회 |
| `GET` | `/api/presets` | 웹 세션 | 저장된 검색 프리셋 목록 조회 |
| `POST` | `/api/presets` | 웹 세션 | 검색 프리셋 추가 |
| `DELETE` | `/api/presets/{preset_id}` | 웹 세션 | 검색 프리셋 삭제 |
| `GET` | `/api/proxy/gallery/{gallery_id}/cover` | 웹 세션 | 작품 표지 이미지 프록시/캐시 |
| `GET` | `/api/proxy/gallery/{gallery_id}/thumb/{page}` | 웹 세션 | 특정 페이지 썸네일 이미지 프록시/캐시 |
| `GET` | `/api/proxy/gallery/{gallery_id}/page/{page}` | 웹 세션 | 특정 페이지 원본 이미지 프록시 |

### 다운로드 · 스테이징 · ZIP 이동
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/api/downloads` | 웹 세션 | 다운로드 큐 및 진행 상태 조회 |
| `POST` | `/api/downloads` | 웹 세션 | 다운로드 작업 등록 |
| `POST` | `/api/downloads/retry-failed` | 웹 세션 | 실패한 다운로드 작업 일괄 재시도 |
| `DELETE` | `/api/downloads/completed` | 웹 세션 | 완료된 다운로드 기록 정리 |
| `DELETE` | `/api/downloads/{gallery_id}` | 웹 세션 | 다운로드 작업 취소 또는 제거 |
| `GET` | `/api/staging` | 웹 세션 | 스테이징 폴더 목록 조회 |
| `POST` | `/api/staging/move` | 웹 세션 | 광고 제거 · ZIP 압축 · 라이브러리 이동 작업 시작 |
| `GET` | `/api/staging/move-logs` | 웹 세션 | 이동 작업 로그 조회 |
| `DELETE` | `/api/staging/move-logs` | 웹 세션 | 이동 작업 로그 초기화 |
| `GET` | `/api/staging/{seg1}/{seg2}` | 웹 세션 | 이동 작업 진행률 조회(`move/{job_id}`) 또는 스테이징 파일 목록 조회 |
| `GET` | `/api/staging/{folder_name}/image/{filename}` | 웹 세션 | 스테이징 내 개별 이미지 미리보기 |
| `DELETE` | `/api/staging/{folder_name}` | 웹 세션 | 스테이징 폴더 삭제 |
| `DELETE` | `/api/staging/{folder_name}/file/{filename}` | 웹 세션 | 스테이징 내 특정 파일 삭제 |
| `POST` | `/api/staging/{folder_name}/file/{filename}/mark-ad` | 웹 세션 | 해당 파일을 광고 해시로 등록 |

### 즐겨찾기 · 나중에 보기 · 열람 기록 · 백업 임포트
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/api/favorites` | 웹 세션 | 즐겨찾기 목록 조회 (정렬·보유 필터 지원) |
| `POST` | `/api/favorites` | 웹 세션 | 즐겨찾기 추가 |
| `DELETE` | `/api/favorites` | 웹 세션 | 즐겨찾기 전체 삭제 |
| `DELETE` | `/api/favorites/{gallery_id}` | 웹 세션 | 즐겨찾기 개별 삭제 |
| `POST` | `/api/favorites/download-missing` | 웹 세션 | 즐겨찾기 중 미보유 작품 일괄 다운로드 |
| `POST` | `/api/favorites/preview-backup` | 웹 세션 | 백업 파일(Pupil/Mihon `.tachibk`/LRR) 미리보기 |
| `POST` | `/api/favorites/import-backup` | 웹 세션 | 통합 백업 즐겨찾기 임포트 (카테고리 선택 지원) |
| `POST` | `/api/favorites/import-pupil` | 웹 세션 | Pupil 백업 파일 임포트 |
| `POST` | `/api/favorites/import-pupil-json` | 웹 세션 | Pupil 백업 JSON 본문 임포트 |
| `GET` | `/api/favorites/export-pupil` | 웹 세션 | 즐겨찾기를 Pupil JSON 형식으로 내보내기 |
| `GET` | `/api/favorite-tags` | 웹 세션 | 즐겨찾기 태그 목록 조회 |
| `POST` | `/api/favorite-tags` | 웹 세션 | 즐겨찾기 태그 추가 |
| `DELETE` | `/api/favorite-tags` | 웹 세션 | 즐겨찾기 태그 삭제 |
| `GET` | `/api/read-later` | 웹 세션 | 나중에 보기 목록 조회 |
| `POST` | `/api/read-later` | 웹 세션 | 나중에 보기 추가 |
| `DELETE` | `/api/read-later/{gallery_id}` | 웹 세션 | 나중에 보기 삭제 |
| `GET` | `/api/history` | 웹 세션 | 열람 기록 조회 |
| `POST` | `/api/history` | 웹 세션 | 열람 기록/진행 페이지 저장 |
| `DELETE` | `/api/history` | 웹 세션 | 열람 기록 전체 삭제 |
| `DELETE` | `/api/history/{gallery_id}` | 웹 세션 | 열람 기록 개별 삭제 |

### LANraragi 호환 API & LRR 관리
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/api/info` | LRR | 서버 정보 (`has_password: 1` 등 LRR 호환 응답) |
| `GET` | `/api/search` | LRR | 아카이브 검색/필터/페이지네이션 |
| `GET` | `/api/search/random` | LRR | 랜덤 아카이브 조회 |
| `GET` | `/api/categories` | LRR | 카테고리 목록 (`CAT_FAVORITES` 가상 카테고리 포함) |
| `POST` | `/api/categories` | 웹 세션 | 카테고리 생성 |
| `GET` | `/api/categories/{cat_id}` | LRR | 특정 카테고리 상세 조회 |
| `PUT` | `/api/categories/{cat_id}` | 웹 세션 | 카테고리 수정 |
| `DELETE` | `/api/categories/{cat_id}` | 웹 세션 | 카테고리 삭제 |
| `GET` | `/api/archives` | LRR | 전체 아카이브 목록 조회 |
| `GET` | `/api/archives/{arcid}/metadata` | LRR | 아카이브 메타데이터 조회 |
| `PUT` | `/api/archives/{arcid}/metadata` | 웹 세션 | 아카이브 메타데이터 수정 |
| `DELETE` | `/api/archives/{arcid}/isnew` | LRR | 아카이브 `NEW` 플래그 해제 |
| `PUT` | `/api/archives/{arcid}/progress/{page}` | LRR | 읽기 진행률 저장 |
| `GET` | `/api/archives/{arcid}/files` | LRR | ZIP 내부 이미지 페이지 목록 조회 |
| `GET` | `/api/archives/{arcid}/page` | LRR | 특정 페이지 이미지 스트리밍 |
| `GET` | `/api/archives/{arcid}/thumbnail` | LRR | 아카이브 썸네일 조회 |
| `GET` | `/api/archives/{arcid}/download` | LRR | 아카이브 ZIP 다운로드 |
| `DELETE` | `/api/archives/{arcid}` | 웹 세션 | 아카이브 삭제 |
| `POST` | `/api/lrr/import-backup` | 웹 세션 | LANraragi 백업 JSON 임포트 |
| `GET` | `/api/lrr/export-backup` | 웹 세션 | LANraragi 백업 JSON 내보내기 (`?pretty=true` 지원) |
| `DELETE` | `/api/lrr/clear-all-new` | 웹 세션 | 모든 아카이브 `NEW` 배지 일괄 해제 |
| `POST` | `/api/lrr/collect-untagged` | 웹 세션 | 태그 없는 아카이브 메타데이터/태그 수집 |
| `POST` | `/api/lrr/rescan` | 웹 세션 | 라이브러리 ↔ `lrr_archives` 재동기화 |
| `GET` | `/api/lrr/info-web` | 웹 세션 | 웹 설정 화면용 LRR 정보 및 API Key 조회 |
| `POST` | `/api/lrr/regenerate-key` | 웹 세션 | LRR API Key 랜덤 재생성 |
| `PUT` | `/api/lrr/api-key` | 웹 세션 | LRR API Key 사용자 지정 |

### 라이브러리 · 중복 스캔
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/api/library/status` | 웹 세션 | 라이브러리 보유 건수/인덱스 상태 조회 |
| `POST` | `/api/library/rescan` | 웹 세션 | `/mnt/library` 디렉터리 재스캔 |
| `GET` | `/api/library/duplicates` | 웹 세션 | 동일 품번(`{ID}`) 중복 파일 목록 조회 |
| `POST` | `/api/library/hash-scan` | 웹 세션 | 표지(첫 이미지) SHA-512 백그라운드 중복 스캔 시작 |
| `GET` | `/api/library/hash-duplicates` | 웹 세션 | 표지 SHA-512 기준 중복 아카이브 그룹 조회 |

### OPDS 1.2 + PSE
| 메서드 | 경로 | 인증 | 설명 |
| --- | --- | --- | --- |
| `GET` | `/opds`, `/api/opds` | OPDS | OPDS 루트 카탈로그 XML 피드 |
| `GET` | `/opds/opensearch.xml`, `/api/opds/opensearch.xml` | OPDS | OpenSearch 설명 XML |
| `GET` | `/api/opds/feed` | OPDS | 아카이브/카테고리별 OPDS 피드 |
| `GET` | `/api/opds/{arcid}/page/{page_num}` | OPDS | PSE 페이지 스트리밍 (`page_num` 기반 읽기 진행률 자동 추정 저장) |

---

## 3. 호환성 세부 규칙

- **LANraragi `arcid` 공식**: 파일 앞 **512,000바이트의 SHA-1 해시**(`ComputeLRRArcID`)를 사용해 기존 Mihon 북마크와 완벽히 호환됩니다.
- **`CAT_FAVORITES` 가상 카테고리**: Honbako 즐겨찾기 중 로컬 라이브러리에 보유 중인 작품을 `★ 즐겨찾기` 카테고리로 자동 노출합니다.
- **OPDS 진행률 자동 저장**: `/api/opds/{arcid}/page/{page_num}` 요청 시 서버 측에서 현재 페이지 진행률을 자동 추정해 DB에 반영합니다.
