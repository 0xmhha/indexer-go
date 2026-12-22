# P6-13 셋째 단계 검토

대상은 `origin/main...HEAD`의 커밋 하나(`0350bc1d`)다.

## 1. 판정

병합해도 된다. 차단할 결함은 찾지 못했다. 고친 동작은 모두 테스트로 확인된다. 아래 지적은 낮은 수준이며 대부분 변경 전부터 있던 것이다.

## 2. 이 변경에서 나온 지적

| 번호 | 수준 | 위치 | 내용 |
|---|---|---|---|
| N1 | 낮음 | `docs/API.md:26`, `pkg/api/chains.go:199` | 문서는 핸들러를 만들 수 없으면 500이라고 쓴다. 읽기 예약 실패는 여전히 503 `chain is not running`이다(동작은 기존). 이 경우를 문서에 덧붙이는 편이 정확하다 |
| N2 | 사소 | `pkg/api/assembly_failures_test.go` | `endpoint: '/graphql'`이 없다는 단언은 새 코드가 큰따옴표를 쓰므로 항상 참이다. 이스케이프 결과를 직접 단언하지 않는다. 다만 `text/template` 변이는 잡힌다 |
| N3 | 사소 | `pkg/api/server.go:400` | 주석은 호출마다 자기 context 안에서 기다린다고 쓴다. 두 번째 호출은 `stopHub.Do`와 `stopBackground`에서 context와 무관하게 첫 호출을 기다릴 수 있다. `pkg/app`은 한 번만 호출하므로 영향이 없다 |

## 3. 변경 전부터 있던 것

| 번호 | 수준 | 위치 | 내용 |
|---|---|---|---|
| E1 | 낮음 | `pkg/api/chains.go:226` | `close`가 닫힘 표시를 남기지 않는다. 그 뒤의 조회는 핸들러를 새로 만들고 아무도 닫지 않는다. 임시 테스트에서 `Stop` 뒤 요청이 200이었고 예약 1건, 해제 0건, 구독 1건이 남았다. HTTP 종료가 시간 초과하거나 `Router()`를 직접 쓸 때 닿는다 |
| E2 | 낮음 | `pkg/api/chains.go:172` | 멈춘 체인의 핸들러와 예약은 재시작 뒤 요청이 오거나 서버가 멈출 때까지 캐시에 남는다 |
| E3 | 낮음 | `pkg/api/chains.go:160` | 저장소를 잠금 밖에서 읽는다. 늦은 요청이 새 핸들러를 이전 저장소의 것으로 바꿀 수 있다. 이번 수정으로 닫힌 핸들러가 남는 결과는 없어졌다 |
| E4 | 낮음 | `pkg/api/chains.go:138` | 이전 핸들러로 처리 중인 요청은 닫힌 예약 때문에 읽기 오류를 받을 수 있다 |
| E5 | 사소 | `pkg/api/chains.go:101` | playground는 `HEAD`에 405를 준다. 체인 id를 퍼센트 인코딩해 요청하면 404다 |

## 4. 확인한 것

- **예약 해제:** 생성 실패, panic, 교체, 서버 종료 경로에서 한 번씩 해제한다. PostgreSQL 예약의 `Close`는 `sync.Once`다.
- **부분 생성 정리:** `chainAPI.Close`는 `sub`, `rpc`, `streams`가 nil이어도 안전하고 두 번 불러도 된다. `routes`와 `rest`는 닫을 것이 없다.
- **panic 전파:** defer가 `recover`하지 않는다. 클라이언트는 전처럼 chi `Recoverer`의 본문 없는 500을 받는다. `cr.mu`는 defer로 풀린다.
- **playground:** 따옴표, `</script>`, 역슬래시, U+2028, `%2f`, 백틱이 모두 문자열 안에 남는다. 템플릿은 endpoint 자리 말고 이전 문자열과 같다. 응답은 전처럼 `text/html`이고 `Content-Length`가 붙는다.
- **라우팅:** 설정에서 유효한 체인 id(`[A-Za-z0-9._-]`)는 `url.PathEscape`가 바꾸지 않는다. playground가 주는 경로는 그 체인으로 간다.
- **Stop:** 시작 전, 만료된 context, 기동 실패 뒤에 두 번 불러도 nil을 돌려준다. `Stop` 뒤 `Start`도 nil이다.
- **문서:** 체인별 스키마에서 빠진 query는 문서에 적은 5개뿐이다. 요청하면 검증 오류다. `currentBalance`와 `nonce`는 null이다.

## 5. 검사 결과

| 검사 | 결과 |
|---|---|
| `gofmt -l pkg/api`, `go vet ./pkg/api/...` | 통과 |
| `go test -race -count=1 ./pkg/api/...` | 통과 |
| 새 동시성 테스트 `-race -count=200`, `GOMAXPROCS=1`과 기본값 | 통과 |
| `go test -count=1 ./pkg/app -run 'MultiChain\|Multichain\|API\|Playground\|Subscription'` | 통과 |
| 이전 소스로 `-overlay` 실행 | 새 테스트 5개와 고친 기댓값 테스트 4개가 실패 |

`TestPlaygroundDefaultEndpoint`는 이전 소스에서 따옴표 모양 때문에만 실패한다.

### 변이

16개 중 14개를 잡았다. 살아남은 것은 둘이다.

- `url.PathEscape` 제거: 유효한 체인 id에서는 결과가 같다.
- `stopBackground`를 defer에서 빼고 정상 종료 뒤에만 호출: HTTP 종료가 실패할 때도 정리한다는 것을 확인하는 테스트가 없다(기존 동작).

## 6. 확인하지 않은 것

- lint, 전체 테스트, PostgreSQL 실행.
- 브라우저에서 playground 열기와 playground의 구독 연결. 외부 호스트에 접속하지 않았다.
- `progress-13c.md`의 변이 12개는 같은 목록이 없어 재현하지 않았고, 따로 고른 16개를 돌렸다.
