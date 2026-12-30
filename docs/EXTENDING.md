# 기능과 API 확장

프로젝트가 indexer를 고치지 않고 자기 기능(처리기), 저장 키, GraphQL 조회, HTTP 경로를 붙이는 방법이다(refactoring plan R6-2). 예제는 `examples/receipts`(정산 컨트랙트의 영수증 조회, P07 재현과 인수 시험)다.

확장 지점은 두 갈래다.

| 바꾸려는 것 | 쓰는 패키지 | 문서 |
|---|---|---|
| 노드 감지, 블록·receipt 디코딩, 헤더 해시, 거래 타입, native 회계 | 어댑터: `pkg/chains`, `pkg/chains/evm` | [체인 커스터마이징 계약](CHAIN_CUSTOMIZATION.md) |
| 블록마다 실행하는 처리, 자기 저장 키, 선언한 표 읽기 | 기능: `pkg/feature`, `pkg/storage`(keyspace 등록), `pkg/features/records` | 이 문서 |
| GraphQL 조회·구독, HTTP 경로, 색인 진행 | `pkg/api`, `pkg/api/graphql`, `pkg/fetch` | 이 문서 |

이전의 `pkg/sdk`는 이 패키지들을 별칭으로 다시 내보내던 창구였다. 지금은 없어졌고, 위 패키지를 직접 쓴다. 호환성 약속은 없다. 쓰는 indexer 버전을 고정하고, 올릴 때 자기 시험을 돌린다.

## 1. 바이너리 구성

등록은 Go 패키지가 로드될 때 한다(`init`). YAML은 이미 링크된 기능을 켜고 설정할 뿐, 코드를 내려받거나 동적으로 로드하지 않는다. 그래서 프로젝트는 자기 바이너리를 만든다. main 패키지가 기능 패키지와 필요한 체인 bundle을 import하고 indexer 명령행(`cmd/cli`)의 `cli.Main`을 부른다. 설정, 명령행 플래그, 수명 관리는 indexer와 같다.

```go
package main

import (
	"os"

	"github.com/0xmhha/indexer-go/cmd/cli"
	_ "example.com/receipts" // 기능과 경로를 등록한다
)

func main() { os.Exit(cli.Main(cli.WithName("receipts-indexer"))) }
```

- 특정 체인용이면 그 체인의 bundle(`x/stablenet/bundle`, `x/arc/bundle`)도 import하고 `cli.WithChain`으로 다른 체인의 노드를 거부하게 한다. 저장소 안의 `x/<chain>/cmd/indexer-<chain>`이 이 모양이다.
- go.mod는 `github.com/0xmhha/indexer-go`를 require한다(저장소 안 예제는 `replace => ../..`).
- 알림 조건식이 쓰는 `cel-go`(v0.31.0)는 분리된 `google.golang.org/genproto/googleapis/api`를 쓴다. 프로젝트의 모듈 그래프에 분리 전의 `google.golang.org/genproto`(2023년 판)가 남아 있으면 `ambiguous import`가 난다. 이때는 `go get google.golang.org/genproto@v0.0.0-20240826202546-f6391c0de4c7` 뒤에 `go mod tidy`를 실행한다(`examples/receipts`도 이렇게 맞췄다).

## 2. 기능

기능은 `init`에서 등록하고, 색인되는 블록마다 그 블록의 저장 트랜잭션 안에서 호출된다. 그래서 기능이 쓴 것은 블록과 함께 commit되고, reorg로 블록이 되돌려지면 함께 되돌려진다.

```go
type totals struct{}

func (totals) Name() string           { return "receipts.totals" }
func (totals) Requires() []string     { return []string{"records"} }
func (totals) OrderIndependent() bool { return true } // 블록 순서와 무관하면 online backfill
func (totals) LogsOnly() bool         { return true } // 선언한 로그만 읽으면 declared 모드에서 실행

func (totals) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(ctx context.Context, b *feature.Block) error {
		// b.Model(블록), b.Receipts(영수증과 로그). kv의 쓰기는 블록과 함께 commit된다.
		return nil
	}))
	return nil
}

func init() {
	feature.Register(totals{})
	storage.RegisterKeyspace("receipts.totals", storage.ChainData, "/x/receipts/") // 재색인 때 지울 키
}
```

- 켜기: `features.<name>.enabled: true`. 자기 설정 절은 `r.Deps().DecodeSettings(name, &settings)`로 읽는다(모르는 키는 시작 오류).
- `feature.Deps`: `Storage`(필요한 포트를 type assertion으로 얻는다. 자기 데이터는 `port.KV`), `Logger`, `Publish`(커밋 뒤 이벤트), `Contracts`·`BlockAt`(노드 조회).
- 블록 처리기가 오류를 내면 그 블록 전체가 취소된다. 같은 블록은 commit된 뒤 다시 처리되지 않는다.
- 실행 순서: 기능은 `Requires`의 기능 뒤에 돈다. `feature.Follower`의 `After`에 든 기능은 켜져 있을 때만 앞선다. 나머지는 이름순이다.
- 산출물 넘기기: 앞 처리기는 `feature.PutArtifact(b, key, v)`로 값을 남기고 뒤 처리기는 `feature.GetArtifact(b, key)`로 받는다. 키는 값을 남기는 패키지가 `feature.NewArtifactKey[T]("기능 이름")`으로 선언한다.
  - 값은 한 블록 트랜잭션의 처리기 실행 동안만 있다. 같은 키를 두 번 남기면 오류이고, 빈 값을 남긴 것은 남기지 않은 것과 다르다.
  - `ok`가 false이면 저장소에서 읽는다. 기능 하나만 backfill할 때는 앞 기능이 돌지 않는다. 순서는 여전히 `Requires`와 `After`로 정한다.
  - 값은 복사하지 않고 함께 쓴다. 남긴 쪽도 받은 쪽도 고치지 않는다. 저장되는 결과는 값을 받든 저장소에서 읽든 같아야 한다.
  - `HandleBlock`을 부른 goroutine에서만 쓴다. `BlockPreparer`와 처리기가 띄운 goroutine에서는 쓰지 않는다.
- reorg: 쓴 데이터는 undo로 자동으로 되돌려진다. 내보낸 이벤트를 철회하려면 `r.OnRollback`으로 `feature.RollbackHandler`를 등록한다.
- 설정이 부분(part)을 정의하는 기능은 `feature.PartRegistrar`(type assertion)로 부분마다 처리기를 등록한다. 더한 부분만 따로 backfill된다.
- 블록 처리와 별개로 오래 도는 부분은 `feature.ServiceRegistrar`(type assertion)의 `OnService`로 `feature.Service`를 등록한다. 기능 하나에 서비스 하나이고 이름은 기능 이름이다. 두 번 등록하면 시작 오류다.
  - 서비스는 API를 서빙하는 프로세스가 `Start`를 부르고 종료할 때 `Close`를 부른다. `node.role: ingest`에서는 시작하지 않는다.
  - `node.role: api`와 `source.feed` 프로세스에는 블록 처리 pipeline이 없다. 여기서는 `feature.ServiceOnly`인 기능(서비스만 있는 기능)만 등록한다.
  - 처리기와 서비스를 함께 가진 기능의 서비스는 그 두 프로세스에서 시작하지 않는다. `Register`도 부르지 않는다.
  - pipeline이 없는 프로세스에서 `Register`는 `Deps`의 `Storage`, `Logger`, `Settings`만 받는다.
  - `Start`는 `feature.ServiceDeps`(`Storage`, `Logger`, `Events`, `Contracts`)를 받는다. 실패하면 아무것도 돌고 있지 않아야 한다.
  - GraphQL 확장은 `Extension.Service(기능 이름)`으로 그 체인의 서비스를 요청 시점에 얻는다. 없으면 nil이다.
- 저장 키: `storage.RegisterKeyspace`로 등록한 prefix 아래는 그 기능의 것이다. indexer는 거기에 쓰지 않고, 재색인 때 지운다. indexer 자신의 키 형식은 바뀔 수 있으므로 port(`port.QueryStore`, `port.RecordReader`)로 읽는다.

## 3. 선언한 표 읽기

`features.records`로 선언한 표(docs/CONFIG.md "선언형 수집")의 레코드를 기능과 API에서 쓴다.

- `records.Settings(deps.DecodeSettings)`: 등록할 때 표 정의(`*declared.Plan`)를 얻는다. `Match(log)`로 로그가 어느 표인지, `Decode(log)`로 필드를 얻는다.
- `records.LookupRecords(ctx, store, plan, table, map[string]string{...}, page)`: `plan`의 선언된 키로 레코드를 찾는다. 가장 이른 것부터 돌려준다. 값은 저장할 때와 같이 정규화한다.
  - HTTP 경로(`api.RegisterRoute`)는 저장소만 받고 설정은 받지 않는다. 키를 코드가 알면 `port.RecordReader`의 `ListRecordsByKey`와 `declared.KeyID`로 읽는다(`examples/receipts`).
    - `KeyID`의 필드 순서는 선언한 키의 순서다. 선언에 없는 키는 오류 없이 빈 목록이 나온다.
    - 그러니 "없음"을 답하기 전에 `port.FeatureStateStore`의 `records/<표>` 상태를 확인한다. 상태가 active이고, 정의의 `keys`에 그 키가 있고, `version`이 없어야 한다.

## 4. API

- `graphql.RegisterExtension(name, func(*graphql.Extension))`: GraphQL 조회·구독을 더한다.
  - 패키지 변수처럼 스키마 하나보다 오래 두는 object, input, enum 타입은 `graphql.SharedObject`, `SharedInput`, `SharedEnum`으로 만든다. 여러 스키마가 동시에 만들어지고 조회되기 때문이다. `SharedObject`의 필드 타입은 만들 때 이미 있어야 한다. 확장 등록 함수 안에서 스키마마다 만드는 타입은 `graphql.NewObject` 등을 그대로 써도 된다.
  - resolver가 실패를 답할 때는 로그를 남기고 돌려주는 대신 `(*graphql.Extension).Failure(message, err, fields...)`의 결과를 돌려준다. 그대로 돌려주거나 `%w`로 감싼다. 실패는 `message`, `fields`와 함께 한 번만 로그에 남는다. 저장소 실패는 클라이언트에게 `internal error`로 보인다. 이 메서드는 스키마를 만들 때 받아 두고 써도 된다.
- `(*graphql.Extension).AddTypeField(typeName, fieldName, field)`: `Block`, `Transaction`, `Receipt`, `Log` 같은 core 객체 타입에 필드를 더한다. 만들고 있는 스키마에만 더해진다. 등록한 확장은 모든 체인의 스키마에 적용되므로, 자료가 없는 체인에서는 `null`을 돌려준다(필드 타입을 nullable로 둔다).
  - resolver의 `p.Source`는 core resolver가 돌려준 값이다. 블록·트랜잭션 등은 `map[string]interface{}`이고 키는 필드 이름이다(예: `p.Source.(map[string]interface{})["hash"]`).
  - 확장 등록 함수 안에서 부른다. 스키마를 만든 뒤에 부르면 panic한다. 같은 타입에 같은 이름의 필드가 있어도 panic한다. 없는 타입 이름도 panic하며 메시지가 더할 수 있는 타입을 알려 준다. `PageInfo`, scalar, enum, input 타입에는 더할 수 없다. 조회마다 만드는 타입(RPC proxy, `executionCalls`의 결과 타입)과 확장이 만든 타입에도 더할 수 없다.
  - `indexer.mode: declared`의 스키마는 core 타입에 닿지 않는다. 더해도 오류는 아니지만 제공되지 않는다.
  - `/graphql/ws` 구독은 `payloadFormat: "graphql"` 연결에서만 스키마로 실행하므로 더한 필드가 그 연결에만 실린다.
- 구독은 `graphql.RegisterSubscription(name, graphql.SubscriptionSpec{...})`(이벤트 타입, 변수로 만드는 필터, 옵션 없는 연결의 payload)과 확장 함수의 `AddSubscription(name, field)`를 함께 등록한다. `AddSubscription`이 없으면 `payloadFormat: "graphql"` 연결이 그 구독을 거절한다. 그 연결은 `Payload`가 돌려준 map을 field의 값으로 실행하므로 키를 필드 이름과 맞춘다. field의 인자는 `Filter`에 같은 이름의 변수로 전달된다. `fromSequence` 인자는 자동으로 붙는다.
- `api.RegisterRoute(api.Route{Method, Pattern, Handler})`: GraphQL 옆에 HTTP 경로를 더한다. `Handler`는 `func(store port.QueryStore, logger *zap.Logger) http.Handler`다. 상태 코드와 고정 JSON 형식이 필요할 때 쓴다. 경로 인자는 `api.URLParam(r, "name")`. 단일 체인 서버(declared 모드 포함)가 mount하고, 멀티체인 서버는 체인마다 `/chains/{id}/<pattern>`에 그 체인의 저장소로 mount한다. 멀티체인에서는 서로 다른 체인의 `Handler` 호출이 동시에 실행될 수 있다. 경로 패턴에 `{id}` 인자가 있으면 체인 id와 겹치므로 멀티체인에서는 mount하지 않는다(경고 로그). `node.role: ingest`(health와 metrics만 제공)는 mount하지 않는다.
- `jsonrpc.RegisterSpec(jsonrpc.Spec{...})`: JSON-RPC 메서드를 설명과 함께 더한다. 이름과 `Handler`는 필수다. `Scope`를 두면 그 스코프(`api.key_scopes`의 이름)를 가진 API 키만 호출한다. `jsonrpc.RegisterMethod(name, fn)`은 설명 없는 조회를 등록한다. 등록은 서버를 만들기 전(`init`)에 한다. 서버는 만들어질 때까지 등록된 메서드만 제공한다. 내장 메서드나 다른 등록과 이름이 겹치면 panic이다. 표준 이름(`eth_chainId`, `eth_getBlockByNumber` 등)도 내장이다([표준 메서드](API.md#표준-메서드)). `notification_`으로 시작하는 이름은 항상 `notify_write` 스코프가 필요하고 snapshot을 쓰지 않는다. 이런 이름에 다른 `Scope`를 적으면 panic이다. `rpc.`로 시작하는 이름은 JSON-RPC 2.0이 예약했으므로 등록하면 panic이다.
- `Spec.Protocols`는 메서드를 제공할 버전이다(`jsonrpc.ProtocolV1`, `jsonrpc.ProtocolV2`). 비우면 v1뿐이다. 모르는 값이나 반복한 값은 panic이다. 한 이름을 버전이 겹치지 않는 두 `Spec`으로 등록할 수 있고, 겹치면 panic이다. v2에서는 `ParamStructure: ParamsByName`의 `Params`와 `Fields`에 없는 이름, 두 번 쓴 이름을 핸들러에 오기 전에 `-32602`로 거절한다. 값의 종류는 검사하지 않으므로(객체 자리에 배열이 온 경우 등) 핸들러가 검사한다. v2의 `notify_` 이름은 `notification_`과 같이 항상 `notify_write` 스코프가 필요하다. 새 오류 코드는 `jsonrpc.ErrorTable`에 더한다.
- 등록한 메서드가 저장소 읽기처럼 서버 쪽에서 실패하면 `jsonrpc.InternalFailure(ctx, d.Logger, message, err, fields...)`를 돌려준다. `-32603`과 `message`로 답하고, `data`는 클라이언트가 읽어도 되는 문구만 담는다(그 밖에는 `internal error`). 원인은 메서드 이름과 함께 로그에 남으므로 따로 기록하지 않는다. `err.Error()`를 `NewError`의 `data`에 넣지 않는다.
- 등록한 메서드는 [OpenRPC 문서](API.md#openrpc-문서)에 실린다. `RegisterSpec`의 `Summary`, `ParamStructure`, `Params`, `Errors`, `Deprecation`이 그대로 문서가 된다. `ParamDescriptor`의 배열 원소는 `Items`, 객체의 필드는 `Fields`, 문자열 형식은 `Pattern`, 배열의 길이는 `MinItems`와 `MaxItems`, 정수의 범위는 `Minimum`과 `Maximum`, `null`을 받는 값은 `Nullable`로 적는다. 필수 문자열은 비어 있지 않다고 실리므로 `""`를 받으면 `MayBeEmpty`를 둔다. `Pattern`은 핸들러가 다른 문자열을 모두 거절할 때만 적는다. `RegisterMethod`처럼 설명 없이 등록하면 `x-undocumented: true`로 실린다.
  - v2로 제공하는 메서드의 결과는 `Spec.Result`(`jsonrpc.ResultSchema`)에 적는다. v2 문서에만 실린다. 비우면 결과 스키마가 `{}`다. 답이 설명과 맞는지는 `pkg/api/jsonrpc/schematest`로 시험한다.
  - `RegisterSpec`은 깨진 문서를 만들 설명을 panic으로 거절한다. 파라미터와 필드의 이름이 비었거나 같은 목록에서 겹칠 때, 필수 파라미터가 선택 파라미터 뒤에 올 때(`ParamStructure`와 무관하다), `Type`이 없거나 모르는 값일 때, 에러의 `Message`가 비었을 때다. `MinItems`나 `MaxItems`가 음수이거나 순서가 뒤집힌 때, `Minimum`이 `Maximum`보다 클 때도 같다.
  - `Pattern`은 Go가 컴파일하고 ECMA 262가 같은 뜻으로 읽는 것만 받는다. Go에만 있는 flag(`(?i)`), 이름 붙인 그룹, `\A`, `\z`, `[[:alpha:]]`, `\p{..}`, `]`로 시작하는 문자 클래스는 거절한다. 비캡처 그룹 `(?:`는 된다. lookahead와 backreference는 Go가 컴파일하지 못한다.
- PostgreSQL 실행 수집의 query는 공개 generation의 read snapshot 안에서 처리한다. GraphQL mutation과 `jsonrpc.RegisterMutationMethod(name, fn)`로 등록한 쓰기는 이 읽기 전용 transaction에서 제외한다. 기존 `jsonrpc.RegisterMethod`는 query 등록이며, DB에 쓰는 확장은 mutation으로 선언해야 한다. 일반 RPC 수집 모드의 읽기/쓰기 동작은 유지한다. GraphQL 확장의 query 필드는 이 snapshot 안에서 실행되므로 resolver에서 노드 RPC를 호출하지 않는다.
- 등록형 GET/HEAD route도 요청 단위 snapshot을 사용한다. 장시간 event/file stream은 `api.Route{Streaming: true, ...}`로 선언하여 연결 전체가 read transaction을 보유하지 않게 한다. stream에서 DB 조회가 필요하면 짧은 작업별로 `port.WithQuerySnapshot`을 사용한다. rewrite/restore 중에는 재시도 오류를 그대로 전달하고 임의0·없음으로 바꾸지 않는다.
- `fetch.IndexingOf(ctx, store)`: 색인한 블록, live loop가 마지막으로 본 노드의 목표 블록(finality 정책 기준), 그 차이(`Lag`). "아직 색인 전"과 "색인이 늦음"을 구분할 때 쓴다(예제의 503 `RPC_STALE`). API 전용 프로세스(`node.role api`)에서는 `Polled`가 false다.
- `model.ExtCodec.JSON`(`*model.ExtJSON`): 모델 확장의 v2 JSON 형식이며 반드시 지정한다. 없으면 `RegisterExtCodec`이 panic한다. 일부러 아무것도 보이지 않는 확장은 `model.NoJSON()`을 쓴다. 최상위에 쓸 이름을 `Names`에 선언하고, `Encode`가 최상위 필드와 `extensions.<키 이름>`에 들어갈 값을 돌려준다. 이름마다 `Members`에 어느 객체에 쓰는 어떤 값인지 적으면 v2 문서의 스키마에 실린다. 적지 않은 이름은 문서에 없다. 표준 필드 이름이나 다른 확장이 선언한 이름을 선언하면 등록이 panic한다. JSON으로 `null`인 값은 뺀다. UTF-8이 아니거나 object key가 겹치는 값은 인코딩 오류다. v2 JSON-RPC 메서드와 v2 알림이 이 형식을 쓴다.

## 5. 시험

`pkg/testchain`이 결정적인 JSON-RPC 시험 체인을 준다(`testchain.NewServer`, 시나리오 `BuildReceipts` 등, `DisableMethod`/`EnableMethod`로 RPC 장애 주입). 예제의 시험은 자기 바이너리를 빌드해 시험 체인을 상대로 설정 파일로 실행하고 HTTP로 확인한다(`examples/receipts/receipts_test.go`). `make test-examples`가 예제를 모두 시험한다.

## 6. 결정성 규약

같은 체인이면 어떻게 색인하든 처리기가 저장하는 값이 같아야 한다. 처음부터 색인할 때, 재색인할 때, 멈췄다 재시작할 때, 기능을 나중에 켜서 backfill할 때(순서 무관 기능은 live와 섞여 online으로), reorg 뒤 다시 색인할 때가 모두 같아야 한다. 그렇지 않으면 재색인한 DB와 운영 중인 DB가 서로 다른 답을 낸다.

처리기(`OnBlock`, `OnPart`, `OnRollback`에 등록한 것)는 다음을 지킨다.

1. 블록과 저장소만 읽는다. 값은 `b.Model`, `b.Receipts`, 그리고 `Deps.Storage`(같은 블록 트랜잭션)에서 얻는다. 시각이 필요하면 블록 시각(`b.Model.Time`)을 쓴다.
2. 시계, 난수, 환경 변수, 파일, 네트워크를 쓰지 않는다(`time.Now`, `math/rand`, `crypto/rand`, `os.Getenv`, `net/http` 등).
3. 노드를 읽을 때는 처리 중인 블록 번호를 넘긴다(`Contracts.CallContract(ctx, msg, number)`, `BalanceAt(ctx, addr, number)`). `nil`(latest)은 live 색인과 backfill에서 다른 값을 준다. 노드 오류는 오류로 돌려준다. 그러면 블록이 취소되고 다시 시도된다. 오류를 삼키고 기본값을 저장하면 노드 상태에 따라 결과가 달라진다.
4. 블록 사이의 상태를 메모리에 두지 않는다. 누적값은 KV에 쓴다(블록과 함께 commit되고 reorg 때 되돌려진다). 메모리 캐시는 KV에 있는 것의 사본일 때만 쓴다.
5. "지금 색인된 높이" 같은 live에서만 맞는 입력을 읽지 않는다. backfill에서는 이 값이 head다.
6. `OrderIndependent`를 선언한 기능은 블록을 어떤 순서로 처리해도 같은 결과를 내야 한다. 같은 블록을 두 번 처리하지는 않는다(실패한 블록은 commit되지 않고, backfill은 commit된 진행 다음부터 잇는다).

처리기 밖의 코드(HTTP 경로의 캐시, 배경 작업)는 시계를 써도 된다. 그런 줄에는 `//feature:nondeterministic <이유>`를 같은 줄이나 바로 윗줄에 단다.

### 확인

`pkg/feature/featuretest`가 두 가지를 확인한다.

- `featuretest.RequireDeterministic(t, featuretest.Check{...})`: 시험 체인을 네 가지로 색인하고 `Prefixes` 아래 키가 모두 같은지 본다. 네 가지는 처음부터, 새 DB에 다시, 절반에서 멈췄다 재시작, `Features`를 head까지 색인한 뒤 켜서 backfill이다. 시계·난수(두 번째), 메모리 상태(세 번째), 순서나 live 입력 의존(네 번째)이 걸린다. declared 모드에서 `records`는 끌 수 없으므로 `Requires`에 둔다(`Features`가 없으면 네 번째는 건너뛴다).
- `Check.Reorg`를 주면 다섯 번째 방식을 더한다. 기본은 꺼져 있다. 시험 체인을 reorg한 뒤 남은 분기만 색인한 새 DB와 키가 같은지 본다. 한 indexer는 실행 중에 live 루프에서 되돌리고, 다른 하나는 멈춰 있다가 다시 시작한 뒤에 되돌린다. 되돌린 뒤에도 메모리 상태를 쓰는 처리기가 걸린다.
  - 블록 트랜잭션 밖에 쓰는 처리기는 새 분기가 같은 키를 다시 쓰지 않을 때만 걸린다. 블록 hash로 만든 키는 걸린다. 높이로 만든 키는 버린 높이 중 하나에서 새 블록이 아무것도 저장하지 않아야 걸린다. 거래나 로그만 저장하는 기능이라면 그 높이에 빈 블록을 쌓는다.
  - 비교하는 것은 `Prefixes` 아래 키뿐이다. 처리기가 내는 이벤트(`OnRollback` 포함), `Prefixes`에 닿지 않는 상태, PostgreSQL의 되돌리기는 비교하지 않는다.
  - `Reorg`는 `Chain.Reorg`로 블록을 버리고, 내용이 다르며 예전 head보다 높은 분기를 쌓는다. `func(*testchain.Chain) { sc.Fork() }`처럼 쓴다.
  - 다음은 아무것도 증명하지 못하므로 거절한다. 버린 블록이 없을 때, 버린 블록이나 새 블록이 `Prefixes` 아래에 남긴 것이 없을 때다. 새 head가 예전 head 이하이거나, 버리는 블록이 undo 창(128블록)보다 많거나, finality가 `finalized`여도 거절한다. `confirmations`는 `Check`에 수를 정하는 필드가 없어 0으로 돈다.
  - `Reorg` 안에서 여러 번 바꿀 때는 중간 분기가 마지막 분기보다 길면 안 된다. indexer가 그 분기를 색인하면 돌아오지 못하고 실패한다.
  - 확인 뒤 시험 체인에는 새 분기가 남는다. 같은 `Check`를 다시 실행할 수 없다.
- `featuretest.RequireNoForbiddenUses(t, dirs...)`: 패키지 소스(시험 파일 제외)에서 2, 3번 위반을 찾는다. 문법만 읽으므로 다른 패키지 안의 호출은 따라가지 않는다.

예제는 `examples/receipts/determinism_test.go`다. indexer의 내장 기능 패키지도 `TestBuiltInFeaturesFollowTheRules`로 검사한다.

내장 `token.metadata`는 토큰을 생성 블록 기준으로, `balance.native`는 처음 보는 계정의 잔액을 처리 블록 직전 기준으로 읽는다. 두 기능은 `feature.StateReader`다. v0.2.15부터 시작할 때 처리할 첫 블록 직전의 상태를 노드에 묻고, 노드가 그 상태가 없다고 답하면 시작을 거부한다(`pkg/app/node_state.go`). 첫 블록은 새 DB의 `indexer.start_height`, 재시작할 때의 다음 색인 블록, 또는 새로 켠 기능의 backfill 시작 블록이다. 블록 0부터 시작하면 상태 검사도 블록 0을 쓴다.

full node도 필요한 높이의 상태를 보관하면 시작할 수 있다. archive 노드가 없고 과거 상태가 지워졌다면, 상태가 남아 있는 높이 바로 다음 블록으로 `indexer.start_height`를 정하거나 해당 기능을 꺼야 한다. 최근 높이부터 시작한 DB에는 그 이전 블록의 색인 결과가 없다. 기능을 끈 DB에서 나중에 켜면 과거 높이부터 backfill할 수 있으므로 상태 검사를 다시 받는다. 노드 종류만으로 시작 가능 여부를 판단하지 말고, 실제 운영 설정과 시작 높이로 확인한다(`TestNodeStateCheckedAtStartup`).

`features.<name>.allow_pruned_state: false`(기본값)는 처리 중에도 적용된다. 필요한 잔액 조회나 토큰의 과거 상태 조회가 실패하면 블록 트랜잭션을 취소하고 live loop가 같은 높이를 재시도한다. 초기 잔액을 0으로 대체하거나 메타데이터를 latest로 읽지 않는다. 계약 자체의 호출 revert는 토큰 판별의 정상적인 응답으로 남긴다. `token.NewContractIndexer`도 기본적으로 과거 상태를 요구하며, 근사 처리가 필요하면 색인 시작 전에 `SetAllowPrunedState(true)`를 호출해야 한다.

`features.<name>.allow_pruned_state: true`는 시작 시 상태 검사를 건너뛰고 처리 중 기존 fallback을 명시적으로 허용한다: `token.metadata`는 latest 상태로 읽고 경고를 남기며 결정성이 깨질 수 있고, `balance.native`는 처음 보는 계정을 0에서 시작하거나 보정을 건너뛰므로 잔액이 틀릴 수 있다. 이 설정은 archive 상태를 복원하지 않는다. 시작 검사 통과는 처리 중 상태 보존을 보장하지 않으며 영구히 지워진 상태는 재시도로 돌아오지 않는다. 노드가 응답하지 않은 오류나 저장 오류는 설정과 관계없이 블록을 취소한다.

## 7. 상태 준비

상태 준비 API는 기존 handler/registrar 인터페이스를 바꾸지 않는 선택 인터페이스다. `feature.BlockPreparer.PrepareBlock`은 여러 블록에서 동시에 호출될 수 있으며 저장·publish·Block 변경 없이 `feature.PreparedHandler`를 반환한다. `Handler`만 기존 순서의 block transaction에서 실행된다. 입력은 block hash로 조회하며(`Deps.BalanceAtHash`, 선택적 `feature.HashContractReader`), `ReadState: true`면 writer가 canonical hash를 검증한다. `Bytes`로 유지하는 payload 크기를 계산해 보고한다. 채널 전달 후 입력을 수정하거나 다른 블록/fork에 재사용하지 않는다. `Deps.PrepareReads`는 `PrepareConcurrency`와 pipeline 공유 permit으로 작업 수를 제한한다. 기존 구현은 이 API 없이 그대로 작동하며 backfill은 기존 ordered handler를 호출한다.

`Deps.StateBatchSize`와 선택적 `Deps.BalanceBatchAtHash(ctx, addresses, hash)` 및 `feature.HashContractBatchReader.CallContractBatchAtHash(ctx, address, calldata, hash)`는 batch 지원을 추가한다. envelope 성공 시 반환값은 입력 순서의 값 배열과 같은 길이의 멤버 오류 배열이다. envelope 오류가 있으면 값 배열은 nil일 수 있다. 호출자는 envelope 성공만으로 모든 값을 사용하지 말고 각 멤버의 오류를 확인한다. hash를 latest로 바꾸거나 미응답 잔액을 0으로 만들지 않는다. 기존 계약 reader 인터페이스에는 메서드를 추가하지 않았다. 공유 permit을 이미 가진 작업에서 `PrepareReads`를 다시 호출하면 교착될 수 있으므로 개별 fallback은 현재 permit 안에서 실행한다.

멀티체인의 기존 `multichain.Indexer` 인터페이스는 유지한다. 선택적 `multichain.NodeHeightObserver`는 `ObserveNodeHeight(ctx, maxAge)`로 raw head와 원래 RPC latency를 함께 제공한다. `maxAge=0`은 독립적인 fresh RPC이며, 양수는 지정한 freshness 범위에서 관측을 공유할 수 있다. production 구현은 최대 1초로 제한한다. 이 인터페이스가 없는 외부 Indexer는 기존 NodeHeight health 조회를 사용한다. finalized/confirmations target을 raw head로 반환하거나 실패를 이전 성공으로 숨기지 않는다.

## 8. 이전 SDK에서 옮기기

| 이전 | 지금 |
|---|---|
| `sdk.Main()` | `os.Exit(cli.Main(cli.WithName(...)))` (`cmd/cli`) |
| `sdk.RegisterFeature`, `sdk.Feature`, `sdk.Registrar`, `sdk.Deps`, `sdk.Block`, `sdk.BlockHandlerFunc` | `feature.Register`, `feature.Feature`, `feature.Registrar`, `feature.Deps`, `feature.Block`, `feature.BlockHandlerFunc` |
| `sdk.KVOf(s)` | `s.(port.KV)` |
| `sdk.RegisterKeyspace(owner, prefixes...)` | `storage.RegisterKeyspace(owner, storage.ChainData, prefixes...)` |
| `sdk.DeclaredTables(deps)`, `sdk.LookupRecords` | `records.Settings(deps.DecodeSettings)`, `records.LookupRecords` |
| `sdk.ProgressOf`, `sdk.Progress` | `fetch.IndexingOf`, `fetch.Indexing` |
| `sdk.RegisterGraphQL`, `sdk.RegisterRoute`, `sdk.URLParam` | `graphql.RegisterExtension`, `api.RegisterRoute(api.Route{...})`, `api.URLParam` |
| `sdk.Store`, `sdk.KV`, `sdk.Page`, `sdk.ErrNotFound` | `port.QueryStore`, `port.KV`, `port.Page`, `port.ErrNotFound` |
| `pkg/sdk/sdktest` | `pkg/feature/featuretest` |
| `//sdk:nondeterministic` | `//feature:nondeterministic` |

엔진만 쓰는 패키지(멀티체인 manager, 알림, RPC proxy, 용량 감시, API 내부, 내장 기능 구현 등)는 `internal/` 아래에 있어 다른 모듈이 import할 수 없다. 확장 지점(`pkg/feature`, `pkg/api`, `pkg/api/graphql`, `pkg/api/jsonrpc`, `pkg/chains`, `pkg/core`, `pkg/storage`, `pkg/fetch`, `pkg/features/records`, `pkg/features/aa`, `pkg/events`, 체인 모듈용 `pkg/capture`·`pkg/window`·`pkg/chainfeed`·`pkg/source`, 시험용 `pkg/testchain`·`pkg/app/apptest`·`pkg/feature/featuretest`)은 `pkg/`에 남는다. `pkg/fetch`와 `pkg/storage`에는 writer와 저장소 구현도 함께 있으므로, 확장 코드는 이 문서가 든 함수만 쓴다. `pkg/features/aa`는 `internal/userop`과 `internal/module`을 가져온다(구현에만 쓴다). 다른 모듈도 이 패키지를 import할 수 있다. 다만 `UserOpIndexer`가 품은 `port.UserOpIndexReader`와 `port.UserOpIndexWriter`의 메서드가 `*userop.UserOperation` 등 `internal/userop` 타입을 별칭 없이 쓰므로, 다른 모듈은 `UserOpIndexer`를 직접 구현할 수 없다. `SetEntryPoints`의 인자 타입 `userop.EntryPointVersion`도 내부 타입이라 다른 모듈은 `nil`만 넘길 수 있고, 그러면 EntryPoint를 하나도 색인하지 않는다. 이 한계는 `pkg/core/port`에서 온 것이고 이동 때문에 생긴 것이 아니다.
