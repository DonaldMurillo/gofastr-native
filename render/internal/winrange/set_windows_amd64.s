#include "textflag.h"

TEXT ·setEntry(SB), NOSPLIT, $0-8
	LEAQ setRangeABI<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

TEXT setRangeABI<>(SB), NOSPLIT|NOFRAME, $0
	MOVQ X1, DX
	MOVQ ·setCallback(SB), AX
	JMP AX
