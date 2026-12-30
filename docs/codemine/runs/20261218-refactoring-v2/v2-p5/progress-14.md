# V2-P5 진행: P5-14 `pkg/projection` 레지스트리

## 만든 것

- `pkg/projection`을 더했다. `Descriptor[D]`와 인스턴스 `Registry[D]`가 있다. `Register`, `Supported`, `Tasks`를 낸다.
- `pkg/app/projections.go` 한 곳에서 summary, lookup, search를 등록한다. 설정 검증과 작업 생성이 이 레지스트리를 쓴다.
- `internal/projection`의 `Supported`와 이름 분기를 지웠다. summary 워커만 `RunSummary`로 남았다.
- `evmlookup.Cursor`가 두 워커의 커서 이름과 정의를 낸다. 워커와 descriptor가 같이 쓴다.

동작은 바꾸지 않았다. 커서 이름과 정의, 출력, 시작 오류 문구, 작업 순서, 재시작과 재편성 처리는 그대로다.

## 결정과 이유

| 결정 | 이유 |
| --- | --- |
| 의존성 타입을 타입 매개변수 `D`로 둔다 | `pkg/projection`은 `derived`라 `pkg/capture`, `pkg/source`, `pkg/chains`를 import할 수 없다. 이 패키지는 표준 라이브러리만 쓴다 |
| `D`의 실제 타입은 `pkg/app`의 `projectionDeps`다 | 세 워커가 쓰는 것은 캡처 저장소, 체인 프로필, 정본 조회 셋뿐이다. lookup과 search는 앞의 둘만 쓴다 |
| `Definition`은 문자열이 아니라 `func(D) string`이다 | lookup과 search의 정의는 체인 프로필에 따라 다르다. 설정 검증은 프로필을 알기 전에 이름만 본다 |
| `Definition`이 없는 descriptor도 거부한다 | 계획의 오류 목록에는 없다. 빠지면 커서 식별자를 알 수 없다 |
| `Task`는 `func(ctx) error`의 별칭이다 | `extraTasks`에 그대로 붙인다 |
| 설정 검증은 `preflightFeedsWith`가 이름 검사 함수를 받는다 | 등록한 이름이 통과하는지 테스트로 확인한다. 외부 등록 지점은 아니다 |

`internal/projection.Run`은 lookup과 search에도 `fresh`가 nil이면 거부했다. 지금은 summary만 거부한다.
저장소나 프로필이 nil이면 lookup과 search는 `port.ErrInvalidData`를 돌려준다. 전에는 `model.ErrCaptureInvalid`였다.
App은 세 값을 항상 채우므로 둘 다 도달하지 않는 경로다.

`check-ast`에는 더할 줄이 없었다. `pkg/projection`은 이미 `derived`에 적혀 있다.

## RED와 GREEN

바꾸기 전에 고정한 동작 두 가지는 기존 코드에서 통과했다.

- 모르는 이름의 시작 오류 문구(단일 체인과 multichain).
- 설정 순서대로 작업이 만들어지고, 커서 이름과 정의가 지금 값이다.

RED는 검증에 검사 함수 인자만 더하고 고정 목록을 그대로 둔 상태에서 냈다.

```
--- FAIL: TestProjectionSettingsFollowTheRegistry
    Error: feed: unsupported independent projection "extra.v1"
```

레지스트리를 연결한 뒤 통과한다. 고정한 두 테스트도 기댓값을 바꾸지 않고 통과한다.

## 검증

- 바뀐 패키지의 `go vet`과 `golangci-lint`: 지적 0건.
- `pkg/projection`, `pkg/capture` 테스트 통과. `internal/projection`과 `evmlookup`에는 테스트 파일이 없다.
- `pkg/app`의 관리 피드와 프로젝션 테스트 45개: Pebble과 PostgreSQL에서 통과.
- 레지스트리와 조립 테스트를 `-race`로 한 번 돌렸다. `goleak`은 `pkg/app`의 `TestMain`이 본다.
- `pkg/projection`은 고루틴을 만들지 않는다.
- `make check-ast`: 새 위반 0건.

코드를 일부러 깨서 11가지를 확인했다. 9가지는 테스트가 잡았고 2가지는 남았다.

- summary 워커의 facts `Consumer` 이름을 바꿔도 테스트가 통과한다. 이 이름은 `Ack`에만 쓰이고 summary 워커는 `Ack`를 호출하지 않아, 겉으로 드러나는 차이가 없다.
- 조립에서 작업 생성 오류를 무시해도 통과한다. 모르는 이름은 앞의 설정 검증이 먼저 거부해 도달하지 않는다.

## P5-15를 위한 사실: 머리를 움직이는 커밋

`facts.Source.Head`는 캡처 상태의 `Through.Number`를 돌려준다(`pkg/source/facts/source.go:103-105`).
값은 `Store.State`로 읽는다(`source.go:81`).

- 값을 올리는 곳은 `capture.Store.Commit` 하나다. `pkg/capture/store.go:245`에서 정하고 `emit`이 저장한다(`store.go:415`).
- 트랜잭션은 `store.go:180`의 `update(...)`다. 이 호출이 nil을 돌려준 뒤가 신호를 보낼 자리다.
- PostgreSQL의 `CaptureAppend`는 바깥 트랜잭션에 묶이지 않는다. 그래서 반환 시점에 커밋이 끝났다.
- 같은 입력을 다시 넣으면 `Through`는 그대로고 nil을 돌려준다(`store.go:223`). 신호가 중복될 수 있다.
- `Reset`은 값을 내리고 generation을 올린다(`pkg/capture/policy.go:38`).

P5-15에서 함께 볼 것이 있다.

- `evmlookup`은 `Head`를 쓰지 않고 `Store.State`의 `Through`를 직접 본다(`pkg/chainfeed/evmlookup/worker.go`).
- `internal/projection`의 `time.NewTicker` 대기는 머리가 아니라 generation 변화를 기다린다. 이 값은 `Reset`이 올린다.
- `evmlookup`의 `wait`도 두 곳에서 쓴다. 하나는 머리, 하나는 generation을 기다린다.
- 그래서 신호는 `Commit`과 `Reset` 두 곳에서 보내야 두 대기가 다 빨라진다. 계획의 "보내는 곳은 한 곳"과 다르다.

## 확인하지 않은 것

- 전체 테스트와 `-count=200`. 동시성 코드는 바꾸지 않았다.
- 프로젝션 작업이 도는 중의 재편성. 기존 관리 피드 테스트가 다루는 범위만 돌렸다.
- 다른 프로세스가 같은 캡처 저장소에 `Commit`하는 구성에서의 신호. P5-15에서 정한다.
