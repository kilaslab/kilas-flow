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
