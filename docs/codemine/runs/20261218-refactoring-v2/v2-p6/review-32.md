# P6-32 검토: 컨트랙트 호출 캐시 키

## 결론

그대로 병합해도 된다. 캐시 키 변경에서 결함은 찾지 못했다. 아래 지적은 모두 낮은 등급이다.

## 1. 지적

1. `internal/rpcproxy/proxy.go`의 `ContractCall`과 `Call`이 builder에 주소, 인자, 블록을 넘기는지 보는 test가 없다. builder만 따로 시험한다. 주소, 인자, 블록이 서로 다른 두 요청이 각각 노드에 가는 test를 더하는 편이 좋다.
2. `internal/rpcproxy/cache.go`의 `ContractCall` 주석은 digest가 키 크기를 제한한다고 말한다. 제한되는 것은 ABI 몫뿐이다. 메서드와 인자는 전처럼 길이 제한 없이 키에 들어간다.

## 2. 확인한 것

| 항목 | 방법 | 결과 |
| --- | --- | --- |
| 답의 입력 | 코드 읽기. 인자 변환, 인코딩, 디코딩, TTL 선택 | 주소, 블록, ABI, 메서드, 인자가 모두 키에 있다. 저장된 ABI의 내용만 빠지며 `progress-32.md`에 적혀 있다 |
| 키의 모호성 | 각 부분의 형식 확인 | 주소, 블록, ABI 표시에는 `:`가 없다. 메서드는 길이가 앞에 있고 인자는 마지막이다. 서로 다른 요청이 같은 키를 만들 수 없다 |
| 캐시 값의 타입 | 키 builder의 모든 호출자 확인 | 종류마다 접두어가 다르고 값 타입이 하나다. type assertion이 다른 종류의 값을 받는 경로는 없다 |
| 동시성 test의 안정성 | 코드 읽기, `-race -count=100 -cpu 1,8` | 통과한다. 늦게 온 호출은 cache를 읽으므로 20ms 대기가 부족해도 노드 요청 수는 늘지 않는다. 5초 대기는 요청 4개가 loopback 서버에 닿는 시간이라 여유가 있다 |

## 3. 변이 검사

overlay로 넣었다. builder 쪽 변이(ABI, 메서드 길이, 주소, 블록, 인자, 종류 구분)와 singleflight 제거는 test가 잡았다. 다음 5개는 살아남았다. 모두 지적 1번에 해당한다.

| 살아남은 변이 |
| --- |
| `ContractCall`이 인자를 넘기지 않는다 |
| `ContractCall`이 주소를 넘기지 않는다 |
| `ContractCall`이 블록 대신 `latest`를 넘긴다 |
| `Call`이 주소를 넘기지 않는다 |
| `Call`이 블록 대신 `latest`를 넘긴다 |

ABI digest를 ABI 길이의 digest로 바꾼 변이와 `stored` 표시를 비운 변이는 고정 문자열을 비교하는 `TestCacheKeyBuilder`만 잡는다.

## 4. 확인하지 않은 것

- `pkg/app` test, PostgreSQL test, lint, `check-ast`는 다시 실행하지 않았다.
- CPU 부하를 따로 준 상태에서는 test를 실행하지 않았다.
