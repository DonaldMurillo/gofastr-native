#include "textflag.h"

TEXT ·setEntry(SB), NOSPLIT, $0-8
	MOVD $setRangeABI<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

TEXT setRangeABI<>(SB), NOSPLIT|NOFRAME, $0
	FMOVD F0, R1
	MOVD ·setCallback(SB), R2
	JMP (R2)
