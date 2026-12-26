// Open the docs page in Chromium and use the form of /v1/offers as a reader does. The script ends with status 1 when
// the page does something that a reader wouldn't expect, or shows something that is hard to read, and says what.
// Usage: node docs_page.mjs <service address> <picture directory>
// PLAYWRIGHT names a directory whose node_modules holds playwright.
import { createRequire } from 'node:module';

const { chromium } = createRequire(`${process.env.PLAYWRIGHT}/`)('playwright');
const [service, pictures] = process.argv.slice(2);

let failed = false;
function check(holds, expectation) {
	console.log(holds ? 'ok    ' : 'FAILED', expectation);
	failed ||= !holds;
}

// Every text with too little contrast that has been seen, the lowest contrast of each kind, and how often a text was
// measured.
const faint = new Set();
const lowest = { label: Infinity, other: Infinity };
let measured = 0;
// The same for the edges of fields and menus.
const faintEdges = new Set();
let lowestEdge = Infinity;
let edgesMeasured = 0;

// Measure every text that the page shows now against the colour behind it, and the edge of every field and menu. The
// label of a control or of a badge needs a contrast of 4.5 to 1, all other text 7 to 1, and an edge 3 to 1.
async function measureContrast(underPointer) {
	// Without something to measure under it, the pointer is moved away, so that no button is measured in its hover look.
	if (underPointer) await underPointer.hover();
	else await page.mouse.move(0, 0);
	await page.waitForTimeout(500);
	const { texts, edges } = await page.evaluate(contrasts);
	for (const text of texts) {
		const kind = text.label ? 'label' : 'other';
		measured++;
		lowest[kind] = Math.min(lowest[kind], text.ratio);
		if (text.ratio < (text.label ? 4.5 : 7)) {
			faint.add(`${text.ratio.toFixed(2)} ${text.element} "${text.words}" ${text.colour} on ${text.ground}`);
		}
	}
	for (const edge of edges) {
		edgesMeasured++;
		lowestEdge = Math.min(lowestEdge, edge.ratio);
		if (edge.ratio < 3) faintEdges.add(`${edge.ratio.toFixed(2)} ${edge.element} ${edge.colour} on ${edge.ground}`);
	}
}

// Runs in the page. It returns each text that can be seen and each edge of a field or menu, with its contrast as WCAG
// computes it. Disabled controls are left out, since WCAG asks nothing of them.
function contrasts() {
	const channels = (colour) => colour.match(/[\d.]+/g).map(Number);
	const over = (top, under) => under.map((c, i) => top[i] * (top[3] ?? 1) + c * (1 - (top[3] ?? 1)));
	const luminance = (colour) =>
		colour
			.map((c) => (c / 255 <= 0.04045 ? c / 255 / 12.92 : ((c / 255 + 0.055) / 1.055) ** 2.4))
			.reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
	const contrast = (one, other) => {
		const [light, dark] = [luminance(one), luminance(other)].sort((a, b) => b - a);
		return (light + 0.05) / (dark + 0.05);
	};
	// The colour of the ground inside an element, its own background included, and how opaque the element is there.
	const behind = (element) => {
		let ground = [255, 255, 255];
		let opacity = 1;
		const chain = [];
		for (let node = element; node; node = node.parentElement) chain.unshift(node);
		for (const node of chain) {
			ground = over(channels(getComputedStyle(node).backgroundColor), ground);
			opacity *= Number(getComputedStyle(node).opacity);
		}
		return { ground, opacity };
	};
	const texts = [];
	for (const element of document.querySelectorAll('body *')) {
		if (element.closest('svg, option, script, style, :disabled')) continue;
		// A field shows its value or, while it is empty, its placeholder, and neither is a text node.
		const control = element.matches('input, select');
		const words = control
			? element.selectedOptions?.[0]?.textContent || element.value || element.placeholder
			: [...element.childNodes]
					.filter((node) => node.nodeType === Node.TEXT_NODE)
					.map((node) => node.textContent.trim())
					.join(' ')
					.trim();
		// A mark such as the star of a required field is drawn by a style sheet and is no text node.
		const drawn = (pseudo) => getComputedStyle(element, pseudo).content.match(/^"(.*\S.*)"$/)?.[1];
		const empty = element.matches('input') && !element.value;
		const parts = [
			[words, empty ? '::placeholder' : null],
			[drawn('::before'), '::before'],
			[drawn('::after'), '::after'],
		].filter(([part]) => part);
		const box = element.getBoundingClientRect();
		if (parts.length === 0 || box.width <= 1 || box.height <= 1) continue;
		if (!element.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
		const { ground, opacity } = behind(element);
		const classes = [...element.classList].slice(0, 2).map((name) => `.${name}`);
		for (const [part, pseudo] of parts) {
			const colour = channels(getComputedStyle(element, pseudo).color);
			const shown = over([...colour.slice(0, 3), (colour[3] ?? 1) * opacity], ground);
			texts.push({
				ratio: contrast(shown, ground),
				label: element.closest('button, select, input, .opblock-summary-method, .info .title small') !== null,
				element: element.tagName.toLowerCase() + classes.join('') + (pseudo ?? ''),
				words: part.slice(0, 30),
				colour: shown.map(Math.round).join(','),
				ground: ground.map(Math.round).join(','),
			});
		}
	}
	// An edge has to stand out both from its field and from what is around the field.
	const edges = [...document.querySelectorAll('input, select, textarea')]
		.filter((field) => !field.matches(':disabled') && field.getBoundingClientRect().width > 1)
		.filter((field) => field.checkVisibility({ visibilityProperty: true, opacityProperty: true }))
		.map((field) => {
			const style = getComputedStyle(field);
			const inside = behind(field).ground;
			const around = behind(field.parentElement).ground;
			// A field without a border has no edge, and then nothing stands out from what is around it.
			const edge = parseFloat(style.borderTopWidth) > 0 ? over(channels(style.borderTopColor), around) : around;
			return {
				ratio: Math.min(contrast(edge, inside), contrast(edge, around)),
				element: `${field.tagName.toLowerCase()}${field.className ? `.${field.className}` : ''}`,
				colour: edge.map(Math.round).join(','),
				ground: around.map(Math.round).join(','),
			};
		});
	return { texts, edges };
}

const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1096, height: 900 }, deviceScaleFactor: 3 });
const requests = [];
page.on('request', (request) => requests.push(new URL(request.url())));
page.on('pageerror', (error) => check(false, `the page runs without an error: ${error.message}`));
await page.goto(`${service}/docs/`);
await page.locator('.opblock').first().waitFor();
check(!(await page.locator('.models').getAttribute('class')).includes('is-open'), 'the list of schemas is closed at first');
await measureContrast();

const operation = page.locator('.opblock').filter({ has: page.locator('[data-path="/v1/offers"]') });
const field = (name) => operation.locator(`tr[data-param-name="${name}"]`);
await operation.locator('.opblock-summary-control').click();
await operation.getByRole('button', { name: 'Try it out' }).click();

async function execute() {
	// The form takes over what was typed after 350 ms.
	await page.waitForTimeout(500);
	await operation.locator('.btn.execute').click();
}

async function send() {
	const answer = page.waitForResponse((response) => new URL(response.url()).pathname === '/v1/offers');
	await execute();
	return new URL((await answer).url()).searchParams;
}

await field('price_min').locator('input').fill('10');
await page.waitForTimeout(500);
await field('price_min').locator('input').fill('');
let query = await send();
check(!query.has('price_min'), 'a field that was emptied is left out of the request');
check([...query.values()].every((value) => value !== ''), 'no parameter is sent without a value');

await field('provider').locator('.json-schema-form-item-add').click();
const item = field('provider').locator('.json-schema-form-item input');
check((await item.inputValue()) === 'hetzner', "a new list item starts with the document's example");
await item.fill('');
query = await send();
check(!query.has('provider'), 'a list item that was emptied is left out of the request');
await field('provider').locator('.json-schema-form-item-remove').click();

await field('cpu_vendor').locator('.json-schema-form-item-add').click();
await field('cpu_vendor').locator('.json-schema-form-item input').fill('amd');
await field('cpu_year_min').locator('input').fill('2020');
await field('sort').locator('select').selectOption('price');
// The page keeps the last answer until the next one is there, so it is cleared to tell the two apart.
await operation.locator('.btn-clear').click();
query = await send();
check(
	query.getAll('cpu_vendor').join() === 'amd' && query.get('cpu_year_min') === '2020' && query.get('sort') === 'price',
	`the query for AMD from 2020 on, by price, is sent as filled in: ${query}`
);
const answer = operation.locator('.live-responses-table tr.response');
await answer.waitFor();
check((await answer.locator('.response-col_status').innerText()).trim() === '200', 'the answer has status 200');
// Without an offer, the checks below would look at a body of a few short lines.
check((await answer.locator('.highlight-code code').innerText()).includes('"source": "'), 'the answer has offers');
await measureContrast();

await operation.locator('.parameters-container').screenshot({ path: `${pictures}/docs-form.png` });
await operation.locator('.responses-wrapper').screenshot({ path: `${pictures}/docs-answer.png` });
await page.evaluate(() => scrollTo(0, 0));
await page.screenshot({ path: `${pictures}/docs-top.png` });
// Text at 200 %: Chromium's zoom shows the page as wide as half the window.
await page.setViewportSize({ width: 548, height: 450 });
await page.screenshot({ path: `${pictures}/docs-zoomed.png` });
await page.setViewportSize({ width: 320, height: 640 });
await page.screenshot({ path: `${pictures}/docs-phone.png` });

check(
	await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
	'on a phone, the page is no wider than the window'
);
// Each of the checks below also fails when it finds nothing to look at, so that a class that a later Swagger UI has
// renamed can't pass it.
check(
	await operation.evaluate((card) => {
		const edge = card.getBoundingClientRect().right;
		const tables = [...card.querySelectorAll('.responses-table')];
		return tables.length > 0 && tables.every((table) => table.getBoundingClientRect().right <= edge);
	}),
	'on a phone, the tables of answers stay inside their operation'
);
const cut = await operation.evaluate((card) => {
	const context = document.createElement('canvas').getContext('2d');
	const boxes = [...card.querySelectorAll('.responses-table select')];
	if (boxes.length === 0) return ['no box was found'];
	return boxes.flatMap((select) => {
		const style = getComputedStyle(select);
		context.font = style.font;
		const type = select.selectedOptions[0].textContent;
		const needed = context.measureText(type).width + parseFloat(style.paddingLeft) + parseFloat(style.paddingRight);
		return needed <= select.clientWidth ? [] : [`${type} needs ${Math.ceil(needed)} of ${select.clientWidth} pixels`];
	});
});
check(cut.length === 0, `on a phone, the boxes of the media types show them whole${cut.map((box) => `; ${box}`).join('')}`);
check(
	await answer.locator('.highlight-code').evaluate((box) => {
		// A long body scrolls inside its box, and any of its lines can come to stand anywhere there. So a button has to
		// stay clear of the whole box, and not only of the lines that show now.
		const body = box.querySelector('pre');
		if (!body?.textContent.trim()) return false;
		const frame = body.getBoundingClientRect();
		const buttons = [...box.querySelectorAll('.copy-to-clipboard, .download-contents')];
		const clear = (button) => {
			const over = button.getBoundingClientRect();
			return frame.right <= over.left || frame.left >= over.right || frame.bottom <= over.top || frame.top >= over.bottom;
		};
		return buttons.length > 0 && buttons.every(clear);
	}),
	'on a phone, no button covers the body of the answer'
);
const noLinks = operation.getByText('No links');
check(
	(await noLinks.count()) > 0 && (await noLinks.filter({ visible: true }).count()) === 0,
	"on a phone, no answer says 'No links' without the name of its column"
);

// What a reader can still open: the list of schemas and one of them, the schema of an answer, the refusal of a value
// and the other operations.
await page.setViewportSize({ width: 1096, height: 900 });
for (const closed of await page.locator('.models-control[aria-expanded="false"]').all()) await closed.click();
await page.locator('.models').getByRole('button', { name: 'Expand all' }).nth(1).click();
await operation.getByRole('tab', { name: 'Schema' }).first().click();
await field('price_min').locator('input').fill('a');
await execute();
await operation.locator('.validation-errors').waitFor();
// The first operation is open already.
for (const control of (await page.locator('.opblock-summary-control').all()).slice(1)) await control.click();
await measureContrast();
// A link under the pointer, and a request that gets no answer.
await page.route('**/v1/offers?**', (route) => route.abort());
await field('price_min').locator('input').fill('');
await execute();
await answer.locator('.response-undocumented').waitFor();
const links = await page.locator('.info a').all();
check(links.length > 0, 'the head of the page has links');
for (const link of links) await measureContrast(link);
// A measurement that found hardly any text would pass without having looked.
check(measured > 300, `the contrast of the texts is measured: ${measured} texts`);
check(
	faint.size === 0,
	`every text stands out from what is behind it, lowest ${lowest.label.toFixed(2)} for labels and ` +
		`${lowest.other.toFixed(2)} for other text${[...faint].map((text) => `\n       ${text}`).join('')}`
);
check(
	edgesMeasured > 0 && faintEdges.size === 0,
	`the edge of every field and menu stands out, ${edgesMeasured} measured, lowest ${lowestEdge.toFixed(2)}` +
		[...faintEdges].map((edge) => `\n       ${edge}`).join('')
);

const foreign = requests.filter((url) => url.protocol.startsWith('http') && url.origin !== new URL(service).origin);
check(foreign.length === 0, `every request goes to the service itself${foreign.map((url) => ` ${url}`).join('')}`);
await browser.close();
process.exitCode = failed ? 1 : 0;
