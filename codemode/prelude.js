// What a script finds besides the language, and what it finds gone. It runs
// before the script, in the same engine; what it keeps in its own variables
// (stringify, the functions of Go), a script cannot change.
(function (tools, call, show, picture, exit, maxString, maxArray, docs, setTimer, clearTimer, yieldNow) {
	"use strict";
	const { parse, stringify } = JSON;
	const E = Error;
	const { defineProperty, getPrototypeOf } = Object;
	const { apply } = Reflect;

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
	const guard = (on, name, size, max, what) => {
		const f = on[name];
		defineProperty(on, name, {
			writable: true, configurable: true,
			value(...args) {
				if (size(this, args) > max) throw new RangeError(`${name}: the ${what} would be longer than ${max}`);
				return apply(f, this, args);
			},
		});
	};
	const number = (args) => (args[0] = Number(args[0])); // once: an object may give another each time
	guard(String.prototype, "repeat", (s, args) => String(s).length * number(args), maxString, "string");
	guard(String.prototype, "padStart", (_, args) => number(args), maxString, "string");
	guard(String.prototype, "padEnd", (_, args) => number(args), maxString, "string");
	const length = (x) => Number(x?.length) || 0;
	guard(Array.prototype, "fill", length, maxArray, "array");
	guard(Array.prototype, "join", length, maxArray, "array");
	guard(Array, "from", (_, args) => length(args[0]), maxArray, "array");

	// What JSON has no word for, and would write as {} or refuse.
	const plain = (_, v) =>
		v instanceof E ? String(v)
		: v instanceof Map || v instanceof Set ? [...v]
		: typeof v === "bigint" ? String(v)
		: v;
	const string = (v) => {
		if (typeof v === "string" || v instanceof E) return String(v);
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
	// tools.name(input): a call starts at once, in the order the script makes
	// them; what comes back is the promise of its result.
	const functions = { __proto__: null };
	tools.forEach(({ name, text }, i) => {
		functions[name] = async (input) => {
			if (text && typeof input !== "string") throw new TypeError(`tools.${name} takes a string`);
			if (!text && input !== undefined && (typeof input !== "object" || input === null)) {
				throw new TypeError(`tools.${name} takes an object: {name: value, ...}`);
			}
			return call(i, text ? input : input === undefined ? "{}" : stringify(input));
		};
	});
	Object.assign(globalThis, {
		tools: Object.freeze(functions),
		text(value) { show(string(value)); },
		image(value) {
			for (const v of Array.isArray(value?.images) ? value.images : [value]) picture(dataURL(v));
		},
		exit() { exit(); },
		// Go gets the function and the time; what else there is goes to the
		// function, as in a browser. NaN is no time: 0.
		setTimeout(f, ms, ...args) {
			if (typeof f !== "function") throw new TypeError("setTimeout takes a function: setTimeout(() => {...}, ms)");
			return setTimer(args.length ? () => f(...args) : f, Number(ms) || 0);
		},
		clearTimeout(id) { clearTimer(Number(id) || 0); },
		yield_control() { yieldNow(); },
	});
	// ALL_TOOLS: [{name, description}], made when it is first looked at.
	if (docs) {
		defineProperty(globalThis, "ALL_TOOLS", {
			configurable: true,
			get() {
				const value = parse(docs());
				defineProperty(globalThis, "ALL_TOOLS", { value });
				return value;
			},
		});
	}
	return {
		string, parse,
		stack: (v) => v instanceof E ? String(v.stack) : "",
		// failure is a call's, thrown where the script awaits it; at is where
		// the script made it: goja keeps no such line of its own.
		failure(message, at) {
			const e = new E(message);
			return defineProperty(e, "stack", { value: `${e}\n${at}`, writable: true, configurable: true });
		},
	};
});
