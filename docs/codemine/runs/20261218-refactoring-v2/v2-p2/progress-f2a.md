# V2-P2-f2a 진행 기록

> 이 문서의 커밋 해시와 기준 브랜치는 main 리베이스 전 값이다. 리베이스로 해시가 바뀌었다.

## 범위
- 결정 D7: 두 `store.go`를 합치지 않는다. 설계서와 특성화 테스트만 만든다. 운영 코드는 바꾸지 않았다.
- 브랜치: `test/native-store-characterization` (리베이스 후 기준은 main).
- 설계서: `v2-p2/design-f2a.md`.

## 추가한 테스트
- `x/arc/nativestore/store_characterization_test.go` (8개), `store_divergence_test.go` (1개)
- `x/stablenet/executor/nodestore/store_characterization_test.go` (7개), `store_divergence_test.go` (3개)
- divergence 파일은 설계서 4절의 결정 전 동작을 고정한다. 통합 때 바뀔 수 있다.
- 비공개 `paths`는 테스트에서 부르지 않는다. `Status`로 같은 사실을 본다.
- 기존 테스트와 기존 헬퍼는 수정하지 않았다. 기존 `fixture`를 재사용했다.

고정한 동작:
- 훅 아홉 곳에서 마커 단계, 데이터/스테이지/백업 존재, 소유 표식, 바닥 기록 파일.
- 마커와 락 파일의 위치(Arc는 부모, StableNet은 노드 디렉터리).
- 중단 → 저널 단계 → `CheckStart`와 `AcquireRun` 차단 → 조기 `Release`의 `ErrPending` → 같은 허가 복구 → `Release` → 반복 `Release`.
- 허가 불일치(`ErrUnsafe`), 위험한 배치 거부(저널을 쓰지 않음), 용량 부족(저널은 남고 스테이지는 없음).
- Arc: 보류 의도 파일 차단, 락 파일 0600 요구, 공유 실행 락, 원본 락 `Close` 실패 시 `copy` 단계 유지, 스냅샷의 `done` 요구와 락 유지.
- StableNet: 보류 의도 파일 무시, 전용 락과 모드 무관, 예약 이름 허용, `Inspect`의 저널 거부.
- StableNet 중단·복구 테스트는 무거워서 다섯 훅(`copy`, `old_rename`, `new_rename`, `cleanup`, `done`)만 실제로 중단한다. 아홉 훅의 파일 상태는 관찰 테스트가 모두 본다. 훅별 복구는 기존 테스트가 이미 덮는다.

## 변경 시 실패하는지 확인한 기록 (변경은 커밋하지 않았다)
1. Arc `CheckStart`에서 보류 의도 검사를 지웠다. 결과: `TestCharacterizeArcCheckStartSeesPendingIntentInsideDataDir`가 `pending intent ignored: <nil>`로 실패했다.
2. Arc `compact`에서 `source.Close()`와 스왑 마커 쓰기 순서를 바꿨다. 결과: `TestCharacterizeArcSourceCloseFailureKeepsCopyPhase`가 `Marker:swap`을 보고 `Marker:copy`를 기대하며 실패했다.
3. StableNet `takeLease`를 `LOCK_SH`로 바꿨다. 결과: `TestCharacterizeStableNetLeaseIsExclusive`가 `second run owner admitted: <nil>`로 실패했다.
세 변경 모두 `git checkout`으로 되돌렸다.

## 발견한 것
- 안전을 깨는 버그는 찾지 못했다.
- 확인 안 됨 한 건: Arc `Release`가 `syncDir(o.DataDir)`를 부르지만 마커는 부모에 있다. 마커 삭제가 디스크에 내려가는지 이 호출로 보장되지 않는다. 사라진 삭제는 안전한 방향(`ErrPending`)으로 실패하고 재시도로 끝난다. fsync 이음매가 없어 재현 테스트는 만들지 못했다.

## 검증
- `go build ./...`, `go vet ./...`: 루트와 `x/stablenet/executor` 모두 종료 코드 0.
- `GOTOOLCHAIN=go1.26.8 make lint`: 0 issues. 첫 실행은 다른 작업의 golangci-lint와 겹쳐 `parallel golangci-lint is running`으로 끝났고 재실행에서 통과했다.
- `go test -count=1 ./x/arc/nativestore/...`: 통과.
- `cd x/stablenet/executor && go test -count=1 ./nodestore/...`: 통과.
- `make test-executor-stablenet`: 통과(`-race`, 전체 executor).
- `make test-chain CHAIN=arc`: 통과. `x/arc/ingress`와 `x/arc/nativeops` 시간 초과는 이번에 없었다.
- 새 테스트 `-race -count=3`(검토 측정): Arc 6초, StableNet 39초. 첫 작성 때의 `-count=20`(Arc 190초, SN 1992초) 결과는 리베이스 전 코드 기준이다.
