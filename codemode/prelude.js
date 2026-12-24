// What a script finds besides the language, and what it finds gone. It runs
// before the script, in the same engine; what it keeps in its own variables
// (stringify, the functions of Go), a script cannot change.
(function (show, picture, exit, maxString, maxArray) {
	"use strict";
	const stringify = JSON.stringify;
	const { defineProperty, getPrototypeOf } = Object;

	// No script made by a script: this one was looked at before it ran, how
	// long it is and how deep, and another would not be.
	for (const f of [function () {}, async function () {}, function* () {}]) {
		defineProperty(getPrototypeOf(f), "constructor", { value: undefined });
	}
	delete globalThis.eval;
	delete globalThis.Function;
	delete globalThis.GoError; // the engine's, for errors of Go
	// Memory by the number, in one call: new ArrayBuffer(2 ** 40).
	const buffers = ["ArrayBuffer", "DataView", "Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array",
		"Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"];
	for (const name of buffers) delete globalThis[name];

	// The same of strings and arrays, which scripts do need: so much at most.
	const guard = (proto, name, size, max, what) => {
		const f = proto[name];
		defineProperty(proto, name, {
			writable: true, configurable: true,
			value(...args) {
				if (size(this, args) > max) throw new RangeError(`${name}: the ${what} would be longer than ${max}`);
				return f.apply(this, args);
			},
		});
	};
	const length = (x) => Number(x?.length) || 0;
	guard(String.prototype, "repeat", (s, [n]) => String(s).length * n, maxString, "string");
	guard(String.prototype, "padStart", (s, [n]) => n, maxString, "string");
	guard(String.prototype, "padEnd", (s, [n]) => n, maxString, "string");
	guard(Array.prototype, "fill", length, maxArray, "array");
	guard(Array.prototype, "join", length, maxArray, "array");
	guard(Array, "from", (_, [x]) => length(x), maxArray, "array");

	// What JSON has no word for, and would write as {} or refuse.
	const plain = (_, v) =>
		v instanceof Error ? String(v)
		: v instanceof Map || v instanceof Set ? [...v]
		: typeof v === "bigint" ? String(v)
		: v;
	const string = (v) => {
		if (typeof v === "string" || v instanceof Error) return String(v);
		if (v instanceof Promise) throw new TypeError("this is a promise, not its value yet: await it first");
		return (typeof v === "object" && v !== null && stringify(v, plain)) || String(v);
	};
	const dataURL = (v) => {
		if (v instanceof Promise) string(v); // says to await it
		const url = typeof v === "string" ? v : v?.image_url;
		if (typeof url !== "string" || !url.startsWith("data:image/")) {
			throw new TypeError("image() takes a picture as a tool gave it, or a data:image/ URL; nothing is fetched from the web");
		}
		return url;
	};
	Object.assign(globalThis, {
		text(value) { show(string(value)); },
		image(value) {
			for (const v of Array.isArray(value?.images) ? value.images : [value]) picture(dataURL(v));
		},
		exit() { exit(); },
	});
	return string;
});
