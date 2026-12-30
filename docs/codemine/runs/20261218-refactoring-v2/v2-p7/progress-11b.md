# P7-11 B 진행 기록: 구조화 조회와 컨트랙트 검색

2026-12-30에 [plan.md](plan.md) §5.4의 P7-11 가운데 둘째 부분을 구현했다.
도구 2개(`indexer_query_relational`, `indexer_search_contracts`), 리소스 `indexer://schema/tables`,
프롬프트 `investigate_block`을 더했다. 새 의존성은 없고 저장소 포트의 메서드도 늘지 않았다.

## 바뀐 것

- `pkg/mcp/tools`: 도구, 리소스, 프롬프트
- `pkg/ai`: 행의 값 하나를 담는 `Cell`. 숫자, 16진수, 참거짓, null만 만들 수 있다.
- `pkg/query`: 조인 정의를 돌려주는 `Catalog.Joins()`

## 설계 결정과 이유

- 카탈로그는 `query.CoreCatalog()`를 쓴다. 저장소 포트에는 카탈로그를 묻는 메서드가 없고, 저장소의 기본값이 이 카탈로그다.
  저장소에 다른 카탈로그를 주는 조립이 생기면 `tools.Options.Catalog`에 같은 것을 줘야 한다.
- 인코딩 열(`Opaque`)과 모르는 종류의 열은 게시하지 않는다. 그런 열이 필요한 유일 키와 조인도 뺀다.
- 값은 `values` 배열로만 받는다. `query.Filter`와 같은 모양이다.
- 인자 검사에서 `query`의 컴파일까지 한다. 그래서 다른 질의의 cursor는 저장소를 부르기 전에 거절한다.
- 저장소에 보내는 질의에는 정렬 열과 행의 블록 열을 더 고른다. 답에는 싣지 않는다.
  호출자의 열은 59개까지다.
- 답보다 높은 블록의 행은 뺀다. snapshot이 없으면 높이를 읽은 뒤 색인한 블록이 보일 수 있기 때문이다.
  `address_transactions`만 읽는 질의에는 블록을 알 수 있도록 `address_transaction` 조인을 더한다.
- 뺀 행이 페이지 끝에 있으면 cursor를 마지막으로 남긴 행에 맞춘다. 남긴 행이 하나도 없는 오름차순 페이지는
  요청의 cursor를 다시 주고 `read_again`을 붙인다. 내림차순은 저장소의 cursor를 그대로 준다.
- 보장하는 범위는 첫 답의 높이 이하 블록의 행이다. 그보다 새 행은 빠질 수 있다. 블록 순서가 아닌 정렬에서
  페이지 중간의 행을 빼면 cursor가 그 행을 지나가기 때문이다. [API](../../../../API.md)에 적었다.
- 정수는 2^53보다 크면 문자열로 쓴다.
- 스키마 리소스는 답 크기에 맞춰 테이블부터 자르고 `omitted_tables`를 적는다.
- 컨트랙트 검색의 이름은 제어 문자와 서식 문자가 있으면 거절한다. 토큰 이름과 심볼은 128바이트에서 자른다.
  항목 하나가 답에 들어가지 않으면 32, 8바이트로 더 자르고, 그래도 넘으면 빼고 `text_omitted`를 붙인다.
- cursor 자리는 페이지 전체가 들어가지 않을 때만 남긴다.
- `mcp.Schema`에 `MinLength`를 더해 이름의 최소 길이를 게시한다. 다른 도구의 게시 형태는 그대로다.
- 조회 인자는 서버와 같은 방식(`mcp.DecodeStrict`)으로 읽는다. 있는 `null`은 거절한다.
- `creator` 페이지를 답 크기 때문에 자르면, 남긴 개수로 저장소를 다시 읽어 cursor를 받는다.
- 답의 높이보다 뒤에 생성한 컨트랙트와 뒤에 발견한 토큰은 싣지 않는다.

## 실행 모드에서 공개 전 행

- `blocks`, `transactions`, `receipts`, `logs`는 `exec_visible_*` view로 읽는다.
- `address_transactions`, `erc20_transfers`, `erc721_transfers`는 view가 없어 기본 테이블을 읽는다.
  코드를 읽어 확인한 바로는 이 테이블에는 기능 처리기만 쓰고, 실행 모드의 기능 처리기는
  `CommitExecution`의 공개 트랜잭션 안에서 돈다. 그 트랜잭션이 `visible_height`도 함께 올리므로 공개 전 행은 보이지 않는다.
- 그 위에 도구가 답의 높이보다 위인 행을 뺀다. 실행 모드의 DB를 만들어 확인하지는 않았다.

## 검증

- 구현 전 코드에서 새 도구 테스트 9개가 실패했다. 등록을 되돌린 상태에서 실제 프로세스 테스트와
  PostgreSQL 페이지 테스트도 실패했다.
- `TestMCPQueryPages`는 4 KiB 응답에서 cursor를 따라가며 잘린 페이지를 이어도 모든 행이 한 번씩 나오는지 본다.
- `TestMCPToolsOfAnAPIProcess`는 `POST /mcp`로 두 도구, 리소스, 프롬프트를 부르고 노드 요청 0건을 확인한다.
- `FuzzQueryArguments`를 30초 실행했다.

## 남은 것

- 도구 3개(이상 탐지 2개, `dry_run_cel`), 리소스 3개, 프롬프트는 셋째 부분의 일이다.
- 선언형 DB는 여전히 두 전송 모두 시작하지 않는다.
