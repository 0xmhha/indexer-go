package consensus

// parseCharWant was produced by the code before the WBFT capability was
// extracted (PRINT_CHARACTERIZATION=1). It must not change.
var parseCharWant = map[string]string{
	"plain":                 "n=25 hash=0xdcc1088cecefad71dd84d07acfb4909f5c93d04dde89f9123337c87118df8cb8 randao=09 prev=1 round=2 tip=5000000000 ts=77 seals=01/96,03/96,05/96,07/96",
	"epoch block":           "n=25 hash=0x8a305e8f647093efa3b64867c5e07b173686f02d9929e7ace296f72ac7c302df randao=09 prev=1 round=0 tip=5000000000 ts=77 seals=01/96,03/96,05/96,07/96 epoch=2@25 validators=[1 0] candidates=[{0x0000000000000000000000000000000000000001 4} {0x0000000000000000000000000000000000000002 6}]",
	"bad candidate address": "error: invalid candidate address length: 19",
	"absent seals and tip":  "n=25 hash=0xe33ac97e76a5a8cb1b5b900e80604412405258ba3570edd41e1bdec840c0cc3f randao=09 prev=1 round=2 tip=0 ts=77 seals=nil,nil,nil,nil",
	"nine elements":         "error: failed to decode WBFT extra: rlp: too few elements",
	"eleven elements":       "error: failed to decode WBFT extra: rlp: input list has too many elements",
	"empty":                 "error: header extra data is empty",
	"not a list":            "error: failed to decode WBFT extra: rlp: expected input list",
}
