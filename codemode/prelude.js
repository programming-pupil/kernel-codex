// What a script finds besides the language, and what it finds gone. It runs
// before the script, in the same engine; what it keeps in its own variables
// (stringify, the functions of Go), a script cannot change.
(function (tools, call, show, picture, exit, maxString, maxArray, maxLevels, docs, setTimer, clearTimer, yieldNow, keep, recall, tell) {
	"use strict";
	const { parse, stringify } = JSON;
	const E = Error;
	const { defineProperty, getPrototypeOf, prototype: object } = Object;
	const { isArray } = Array;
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
	// Lesson 74: an array that holds itself has no bottom, and flat(Infinity) is
	// Go code, which goes down for it, call in call, until Go ends the program.
	const { flat } = Array.prototype;
	const { min } = Math;
	defineProperty(Array.prototype, "flat", {
		writable: true, configurable: true,
		value(depth = 1) {
			depth = Number(depth);
			const out = apply(flat, this, [min(depth, maxLevels)]);
			for (let i = 0; depth > maxLevels && i < out.length; i++) {
				if (isArray(out[i])) throw new RangeError(`flat: more than ${maxLevels} arrays, one in the other: does one hold itself?`);
			}
			return out;
		},
	});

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
	// Lesson 73: what a script may keep for the next is what JSON brings back
	// as it was. The rest it would drop, or make {} or null of, without a
	// word: a Map with two thousand orders would come back empty.
	const same = (_, v) => {
		const no = (what, how) => { throw new TypeError(`${what} cannot be stored: ${how}`); };
		switch (typeof v) {
		case "function": case "symbol": return no(`a ${typeof v}`, "store data only");
		case "bigint": return no("a BigInt", "store String(n)");
		case "number": return v - v === 0 ? v : no(String(v), "store null, or a string");
		case "object": break;
		default: return v;
		}
		if (v === null || isArray(v)) return v;
		if (v instanceof E) return String(v);
		if (v instanceof Promise) return no("a promise", "await it first");
		if (v instanceof Map) return no("a Map", "store [...map], and load it with new Map(load(key))");
		if (v instanceof Set) return no("a Set", "store [...set], and load it with new Set(load(key))");
		const p = getPrototypeOf(v);
		return p === null || p === object ? v : no(`a ${v.constructor?.name || "special object"}`, "store a plain object with what you need of it");
	};
	const named = (key) => {
		if (typeof key === "number") return String(key);
		if (typeof key !== "string" || key === "") throw new TypeError("the key is a string: store(key, value), load(key)");
		return key;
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
		notify(value) {
			const said = string(value);
			if (!said.trim()) throw new TypeError("notify() takes something to say");
			if (said.length > maxArray) throw new RangeError("notify() is for a line or two: text() shows what is long");
			tell(said);
		},
		store(key, value) {
			key = named(key);
			const json = stringify(value, same);
			if (json === undefined) throw new TypeError(`store(${stringify(key)}): there is no value, it is undefined`);
			const wrong = keep(key, json);
			if (wrong) throw new RangeError(`store(${stringify(key)}): ${wrong}`);
		},
		load(key) {
			const json = recall(named(key));
			return json === undefined ? undefined : parse(json);
		},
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
