# 진행 기록: v2의 `wbft_*`와 `stablenet_*`

## 결론

v2에 StableNet 메서드 9개를 더했다. `stablenet_getTotalSupply`와 `stablenet_listActiveValidators`는 저장한 값이 이름과 달라 보류했다. v1과 GraphQL의 코드는 바꾸지 않았다.

## 바꾼 것

- `wbft_getBlockExtra`, `wbft_getEpoch`, `wbft_getBlockSigners`, `wbft_getValidatorSigningStats`.
- `stablenet_listActiveMinters`, `stablenet_getMinterAllowance`, `stablenet_listBlacklistedAddresses`, `stablenet_getProposal`, `stablenet_listProposalVotes`.
- 코드는 `x/stablenet` 아래 두 `api` 패키지의 새 파일에 있다. `pkg/api/jsonrpc`와 저장소는 바꾸지 않았다.

## 설계에서 고른 것

- 목록의 커서는 마지막 주소다. 색인 key를 그 뒤부터 읽으므로 페이지 비용이 깊이에 따라 늘지 않는다.
- 읽지 못한 투표나 index key는 건너뛰지 않고 오류로 답한다.
- epoch 0이 블록 0에 저장돼 있을 때만 epoch 번호를 답한다. 중간에서 시작한 색인은 번호를 기본 길이로 추정하기 때문이다.
- 블록과 그 기록을 함께 읽는 메서드는 앞뒤의 블록 hash가 같을 때만 답한다. 서명 개수는 처음 읽은 최신 높이 아래로 자른다.
- proposal 없이 투표만 있으면 앞선 투표가 빠진 것이라 `-32054`로 답한다.
- 서명 통계는 비율과 validator 순번을 뺀다. 순번은 epoch마다 달라진다.

## 남은 것

- v0.4.0 이하로 색인한 데이터베이스는 실패한 실행을 `executed`로 저장했다. v0.4.1이 parser를 고쳤고, 그 데이터는 다시 색인해야 바로잡힌다.
- 거버넌스 burn은 `Burn`과 `BurnExecuted`를 함께 남긴다. 총 공급량에서 두 번 빠진다. burn 목록도 겹칠 것으로 추정한다. 고치지 않았다.
- genesis의 공급량, minter, blacklist, 거버넌스 member는 저장되지 않는다.
- mint가 allowance를 줄이는 것은 이벤트가 없어 반영하지 않는다.
- proposal의 찬성과 반대 개수는 갱신하는 코드가 없다.
- v1과 GraphQL은 해석하지 못하는 투표를 빼고 답한다.
