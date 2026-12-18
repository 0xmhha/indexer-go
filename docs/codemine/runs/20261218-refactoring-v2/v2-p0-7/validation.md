# V2-P0-7 검증

검증한 커밋은 `fix/jsonrpc-filter-caps`의 `7c2f012`다(검토 문서 커밋 전). 기준은 main `e2d565e`다.
로컬 Go는 `go1.26.12`다. lint만 `GOTOOLCHAIN=go1.26.8`로 돌렸다.
Go 명령은 샌드박스 밖에서 돌렸다. 네트워크는 httptest와 루프백만 썼다.

## 1. 실행 결과

| 명령 | 결과 |
| --- | --- |
| `go build ./...` | 통과 |
| `go vet ./...` | 통과 |
| `GOTOOLCHAIN=go1.26.8 make lint` | 통과, `0 issues.` |
| `go test -count=1 ./pkg/api/... ./internal/api/... ./internal/config/...` | 통과, ok 10개, 실패 0 |
| `go test -count=1 ./pkg/app -run 'TestSchemaSnapshot\|TestMethodsStayServed\|TestFrontendDocuments\|Config\|Multi'` | 통과(8.4s). 맞는 시험 27개, SKIP 3개(선택형 라이브 RPC, PostgreSQL 전용) |
| `go test -count=1 ./pkg/app -run 'TestControlledRPCMultiChainIsolation\|TestMulti' -v` | 통과, PASS 11개 |

시험 뒤 `git status`가 깨끗했다. `go.mod`, `go.sum`의 main 대비 diff는 0줄이다.

## 2. RED → GREEN 증거

수정 코드를 하나씩 되돌려 시험이 실패하는지 봤다. 매번 `git checkout --`로 되돌렸고 `git status`가 빈 것을 확인했다.

| 되돌린 곳 | 실패한 시험 |
| --- | --- |
| 클라이언트 상한 검사(`filter_manager.go:166-168`) | `TestManagerCapsFiltersPerClient`, `TestManagerExpiryReturnsClientSlot`, `TestManagerFallbackBucket`, `TestCreateMethodsReturnLimitExceededPerClient`, `TestNoClientAddressUsesOneBucket`, `TestTrustedProxyClientsAreSeparate`, `TestClientCapConcurrent`, `TestJSONRPCFilterCapPerClient` |
| 슬롯 반환(`deleteLocked`의 감소) | `TestManagerCapsFiltersPerClient`, `TestManagerExpiryReturnsClientSlot`, `TestCreateMethodsReturnLimitExceededPerClient`, `TestClientCapConcurrent`, `TestFilterCapRejectsExcess` |
| 컨텍스트 주소 싣기(`withClientAddr`가 `r`를 그대로 반환) | `TestClientIPCarriesAddressInContext`, `TestTrustedProxyClientsAreSeparate`, `TestJSONRPCFilterCapPerClient` |
| `eth_getLogs` 크기 검증(`methods_logs.go:146-148`) | `TestLogFilterSizeCaps` |
| 전역 상한 검사(`filter_manager.go:163-165`) | `TestFilterCapRejectsExcess`만 실패. `TestEthNewFilterAtCapReturnsLimitExceeded`는 통과(review.md n1) |

## 3. 동시성

새 시험 8개(`TestManagerCapsFiltersPerClient`, `TestManagerExpiryReturnsClientSlot`, `TestManagerFallbackBucket`, `TestCreateMethodsReturnLimitExceededPerClient`, `TestNoClientAddressUsesOneBucket`, `TestTrustedProxyClientsAreSeparate`, `TestLogFilterSizeCaps`, `TestClientCapConcurrent`)를 `-run`으로 지정했다.

| 대상 | `GOMAXPROCS=1 -race -count=200` | 기본값(CPU 10개) `-race -count=200` |
| --- | --- | --- |
| `pkg/api/jsonrpc` 새 시험 8개 | ok 14.9s | ok 15.0s |
| `pkg/api` `TestJSONRPCFilterCapPerClient` | ok 2.9s | ok 2.7s |
| `internal/api/middleware` `TestClientIPCarriesAddressInContext` | ok 1.4s | ok 1.7s |
| 임시: 같은 클라이언트 경합 + 동시 만료 + 이중 제거 | ok 27.7s | ok 6.0s |

임시 시험은 review.md m3에 적은 형태다. 돌린 뒤 지웠다.

## 4. 임시 시험

아래 시험 파일을 만들어 돌리고 지웠다. 결과는 review.md 3장에 적었다.

| 파일(삭제함) | 본 것 | 결과 |
| --- | --- | --- |
| `internal/api/middleware/zz_review_tmp_test.go` | 13케이스에서 컨텍스트 주소 = 속도 제한 키(IPv4, IPv6, IPv4-mapped, zone, 위조 헤더, 신뢰 프록시 전달) | 통과 |
| `pkg/api/jsonrpc/zz_review_tmp_test.go` | 같은 클라이언트 경합, 배치 3개 중 세 번째 `-32060`, 토픽 형태 6종, 제네시스 `blockHash` + 주소 1,001개 | 통과. 제네시스는 `err=<nil>`(n2) |
| `pkg/api/zz_review_tmp_test.go` | `/chains/a/rpc`의 상한과 클라이언트 구분 | 통과 |
| `internal/config/zz_review_tmp_test.go` | 로그 리터럴 시험이 받는 오류 | 둘 다 `api.jsonrpc.max_filters_per_client must be positive`(m1) |

## 5. 위생

- diff 추가 줄에서 `[A-Z]{2,}[0-9]*-[0-9]+`, 로컬 경로, 사내 도메인을 찾았다. 코드와 공개 문서에는 없다. 실행 기록 문서의 단계 이름만 있다.
- 커밋 메시지 5개에도 없다.
- `git merge-tree --write-tree origin/main HEAD`는 충돌 없이 끝났다(origin/main `0b0e9e4`).
