# 리뷰 35: 노드 응답의 범위 검사

## 결론

고친 뒤 병합한다. 바뀐 코드는 검사를 통과했다. 두 곳을 더 고친다.

## 고칠 것

| 심각도 | 위치 | 내용 |
|---|---|---|
| 중간 | `pkg/fetch/backfill.go:68` | declared 모드의 backfill은 노드를 읽는데 guard가 없다. `recover.go:162`의 백그라운드 경로와 시작 경로가 모두 해당한다. progress-35의 "저장된 블록을 읽는 경로" 설명도 고친다. |
| 낮음 | `x/stablenet/systemcontracts/parser.go:374` | topic 개수 검사가 없다. 다른 parser처럼 추가한다. |

## 참고

- `/health`는 한 블록이 계속 실패해도 `ok`다. 오류 로그와 멈춘 색인 높이로만 알 수 있다. 기존 동작이다.
- `WithReceiptDecoder`로 바꾼 디코더에는 null 검사가 적용되지 않는다. 저장소 안에는 그런 사용처가 없다.

## 확인한 것

- **결과 동일성**: HEAD의 함수와 차등 fuzz를 했다. system contract 4개는 45초, revert reason은 20초 실행했다. 값이 달라지는 입력은 offset이나 length 워드가 uint64를 넘는 경우뿐이다. 이전에는 하위 64비트를 읽어 값을 저장할 수 있었고, 지금은 빈 값을 저장한다. 표준 ABI 인코딩에서는 나오지 않으므로 기존 데이터베이스에는 영향이 없다고 본다. 직접 지정한 EntryPoint가 비표준 인코딩을 내는 경우만 예외다.
- **guard**: semaphore와 block transaction은 `defer`로 해제된다. writer의 panic은 stack을 한 번 기록한다. `errgroup` v0.17.0은 다시 panic하지 않는다. `singleflight`는 RPC proxy에만 있다.
- **재시도**: live loop와 수집 큐는 실패 뒤 `RetryDelay`를 기다린다. 체인마다 fetcher가 따로다.
- **URL 노출**: 이번 변경이 새로 로그에 넣는 URL은 없다.
- **테스트**: 바꾼 패키지의 `-race`, panic 테스트 `-race -count=200`(GOMAXPROCS=1, 기본값), 관련 `pkg/app` 테스트가 통과했다.
- **간헐 실패**: `TestManagedSourceLookupRestartReorgAndReadonlyAPI`는 변경본과 HEAD에서 각각 5회 통과했다. `source_lookup_test.go:64`의 1초 대기가 부하에 약해 보인다. 실패 지점 기록이 없어 원인은 확인하지 못했다. 이 테스트 경로에서 정상 입력의 동작은 바뀌지 않으므로 변경이 원인일 가능성은 낮다고 본다.
- **mutation**: 21개를 모두 테스트가 잡았다.

## 확인하지 않은 것

- lint, `check-ast`, `check_docs`, PostgreSQL
- RLP 디코더 fuzz
- `x/arc`, `x/stablenet/executor`의 고루틴
- RPC 오류 문자열에 담긴 URL의 redaction(기존 경로)

## 반영

- `readLogBlocks`가 panic을 오류로 바꾼다. 수집과 declared 모드의 backfill이 같은 함수로 읽는다. 테스트를 추가했다.
- `MasterMinterChanged`의 topic 개수를 검사한다.
- `pkg/chains/evm`의 `WithReceiptDecoder`와 `/health`는 이번에 바꾸지 않았다.
