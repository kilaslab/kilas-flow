package goja

import "testing"

func TestNegativeZeroIsFoundAsZero(t *testing.T) {
	testScript(`
	const list = [1, -0], sparse = [, -0], floats = new Float64Array([1, -0]), small = new Float32Array([-0, 1]), whole = new Int8Array([1, -0]);
	[
		list.includes(0), list.includes(-0), [0].includes(-0), list.includes("0"), list.includes(false), list.includes(0n), sparse.includes(0),
		list.indexOf(0), floats.includes(0), floats.indexOf(0), floats.lastIndexOf(-0), small.indexOf(0), whole.includes(-0), floats.includes(2),
		new Float64Array([NaN]).includes(NaN), new Float64Array([NaN]).indexOf(NaN), [NaN].includes(NaN),
	].join()`,
		asciiString("true,true,true,false,false,false,true,1,true,1,1,0,true,false,true,-1,true"), t)
}

func TestIncrementGivesAnInteger(t *testing.T) {
	testScript(`
	let up = -0, down = -0, half = 0.5; up++; down--; half += 0.5; half++;
	const seen = new Map([[up, "one"]]), one = {}; one[up] = 1;
	[[up].includes(1), [down].includes(-1), [half].includes(2), seen.get(1), new Set([down]).has(-1), Object.is(up, 1), one[1]].join()`,
		asciiString("true,true,true,one,true,true,1"), t)
}

func TestMathSignGivesANumber(t *testing.T) {
	testScript(`["x", undefined, null, false, "", -0, "-3", 7].map((v) => { const s = Math.sign(v); return typeof s + (Object.is(s, -0) ? "-0" : s); }).join()`,
		asciiString("numberNaN,numberNaN,number0,number0,number0,number-0,number-1,number1"), t)
}
