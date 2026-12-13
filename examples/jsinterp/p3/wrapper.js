export async function increment(value) {
	return (await Promise.resolve(value)) + 1;
}

export async function evalPath(path) {
	await import(path);
}
