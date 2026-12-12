<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import { Button } from '#lib/components/ui/button/index.js';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import { Card, CardContent } from '#lib/components/ui/card/index.js';
	import {
		api,
		type SearchResult,
		type PlaceEntry,
		formatPersonName,
		formatGenDate,
		formatLifespan
	} from '#lib/api/client.js';
	import {
		readEnum,
		readFlag,
		readPositiveInt,
		setQuery,
		withQuery,
		type QueryValues
	} from '#lib/utils/urlState.js';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import PrivacyBadges from '#lib/components/PrivacyBadges.svelte';
	import ProfilePhoto from '#lib/components/ProfilePhoto.svelte';

	const SORTS = ['relevance', 'name', 'birth_date', 'death_date'] as const;
	const PAGE_SIZE = 20;
	const API_MAX_LIMIT = 100; // The API's cap on `limit` per request
	// Cap on a `limit` read from the URL, so a shared link fetches at most
	// MAX_URL_LIMIT / API_MAX_LIMIT pages. Load more can still grow past it.
	const MAX_URL_LIMIT = 1000;
	const DEFAULTS = { sort: 'relevance', limit: PAGE_SIZE } as const;
	// Each sort's natural direction is its default order, as on /persons: best
	// match first for relevance, otherwise ascending (A-Z, oldest first). The URL
	// carries `order` only when it differs, so a bare `sort=birth_date` is
	// oldest first on both pages.
	function naturalOrder(s: (typeof SORTS)[number]): 'asc' | 'desc' {
		return s === 'relevance' ? 'desc' : 'asc';
	}

	// Form state
	let query = $state('');
	let fuzzy = $state(false);
	let soundex = $state(false);
	let birthYearFrom = $state('');
	let birthYearTo = $state('');
	let deathYearFrom = $state('');
	let deathYearTo = $state('');
	let birthPlace = $state('');
	let deathPlace = $state('');
	let sort = $state<(typeof SORTS)[number]>(DEFAULTS.sort);
	let order = $state<'asc' | 'desc'>(naturalOrder(DEFAULTS.sort));

	// Results state
	let results: SearchResult[] = $state([]);
	let total = $state(0);
	let loading = $state(false);
	let searched = $state(false);
	let limit = $state<number>(DEFAULTS.limit);
	let error: string | null = $state(null);

	// Place autocomplete state
	let allPlaces: PlaceEntry[] = $state([]);
	let birthPlaceSuggestions: PlaceEntry[] = $state([]);
	let deathPlaceSuggestions: PlaceEntry[] = $state([]);
	let showBirthPlaceDropdown = $state(false);
	let showDeathPlaceDropdown = $state(false);
	let birthPlaceHighlight = $state(-1);
	let deathPlaceHighlight = $state(-1);

	// Derived state
	// The draft form has criteria by the same rule as the submitted search.
	let hasAnyCriteria = $derived(
		hasCriteria({
			q: query,
			fuzzy,
			soundex,
			birth_from: birthYearFrom,
			birth_to: birthYearTo,
			death_from: deathYearFrom,
			death_to: deathYearTo,
			birth_place: birthPlace,
			death_place: deathPlace
		})
	);

	// The submitted search lives in the URL (see urlState.ts): the form is a
	// draft until submitted, and the results always match the URL, so Back from a
	// result, reload and a copied link all show the same search again.
	const urlSearch = $derived(page.url.search);
	$effect(() => {
		const search = urlSearch;
		untrack(() => applyUrl(new URLSearchParams(search)));
	});

	// The criteria of the submitted search, read from the URL. Searches use these,
	// never the form, so sort, order and Load more refine what was submitted.
	type Criteria = {
		q: string;
		fuzzy: boolean;
		soundex: boolean;
		birth_from: string;
		birth_to: string;
		death_from: string;
		death_to: string;
		birth_place: string;
		death_place: string;
	};
	let submitted: Criteria | null = null;

	function readCriteria(params: URLSearchParams): Criteria {
		return {
			q: params.get('q') ?? '',
			fuzzy: readFlag(params, 'fuzzy'),
			soundex: readFlag(params, 'soundex'),
			birth_from: params.get('birth_from') ?? '',
			birth_to: params.get('birth_to') ?? '',
			death_from: params.get('death_from') ?? '',
			death_to: params.get('death_to') ?? '',
			birth_place: params.get('birth_place') ?? '',
			death_place: params.get('death_place') ?? ''
		};
	}

	function hasCriteria(c: Criteria): boolean {
		return [c.q, c.birth_from, c.birth_to, c.death_from, c.death_to, c.birth_place, c.death_place].some(
			(v) => v.trim().length > 0
		);
	}

	function applyUrl(params: URLSearchParams) {
		const criteria = readCriteria(params);
		// Fill the form only when the URL's criteria changed (load, a submitted
		// search, Back/Forward), so refining keeps an unsubmitted draft as typed.
		if (JSON.stringify(criteria) !== JSON.stringify(submitted)) {
			query = criteria.q;
			fuzzy = criteria.fuzzy;
			soundex = criteria.soundex;
			birthYearFrom = criteria.birth_from;
			birthYearTo = criteria.birth_to;
			deathYearFrom = criteria.death_from;
			deathYearTo = criteria.death_to;
			birthPlace = criteria.birth_place;
			deathPlace = criteria.death_place;
		}
		submitted = criteria;
		sort = readEnum(params, 'sort', SORTS, DEFAULTS.sort);
		order = readEnum(params, 'order', ['asc', 'desc'] as const, naturalOrder(sort));
		limit = readPositiveInt(params, 'limit', DEFAULTS.limit, MAX_URL_LIMIT);
		if (hasCriteria(criteria)) {
			performSearch();
		} else {
			searchSeq++; // Drop any search still in flight for the previous URL
			loading = false;
			results = [];
			total = 0;
			searched = false;
			error = null;
		}
	}

	function formQuery(): QueryValues {
		return {
			q: query.trim(),
			fuzzy,
			soundex,
			birth_from: birthYearFrom.trim(),
			birth_to: birthYearTo.trim(),
			death_from: deathYearFrom.trim(),
			death_to: deathYearTo.trim(),
			birth_place: birthPlace.trim(),
			death_place: deathPlace.trim(),
			sort,
			order,
			limit
		};
	}

	// Writes `values` to the URL, which runs the search. A new search writes the
	// whole form and is navigation-level (push); re-sorting or loading more
	// changes only those keys, keeping the submitted criteria (replace).
	function navigate(values: QueryValues, push: boolean) {
		const url = page.url;
		const defaults = { ...DEFAULTS, order: naturalOrder(sort) };
		if (withQuery(url, values, defaults) === url.pathname + url.search) {
			// Nothing changed, so no navigation: run it again as asked.
			performSearch();
			return;
		}
		setQuery(url, values, { push, defaults });
	}

	// Load places on mount
	$effect(() => {
		loadPlaces();
	});

	// Debounced birth place filtering
	$effect(() => {
		const val = birthPlace;
		const timer = setTimeout(() => {
			birthPlaceSuggestions = filterPlaces(val);
		}, 300);
		return () => clearTimeout(timer);
	});

	// Debounced death place filtering
	$effect(() => {
		const val = deathPlace;
		const timer = setTimeout(() => {
			deathPlaceSuggestions = filterPlaces(val);
		}, 300);
		return () => clearTimeout(timer);
	});

	async function loadPlaces() {
		try {
			const result = await api.getPlaceHierarchy();
			allPlaces = [...result.items];
			// Load child places in parallel to avoid N+1 serial waterfall
			const childPromises = result.items
				.filter((place) => place.has_children)
				.map((place) =>
					api
						.getPlaceHierarchy(place.id)
						.catch(() => ({ items: [] as PlaceEntry[] }))
				);
			const childResults = await Promise.all(childPromises);
			allPlaces = [...allPlaces, ...childResults.flatMap((r) => r.items)];
		} catch {
			// Silently fail — autocomplete is optional
		}
	}

	function filterPlaces(input: string): PlaceEntry[] {
		if (!input.trim()) return [];
		const lower = input.toLowerCase();
		return allPlaces
			.filter(
				(p) =>
					p.full_name.toLowerCase().includes(lower) || p.name.toLowerCase().includes(lower)
			)
			.slice(0, 10);
	}

	function selectBirthPlace(place: PlaceEntry) {
		birthPlace = place.full_name;
		showBirthPlaceDropdown = false;
		birthPlaceHighlight = -1;
		birthPlaceSuggestions = [];
	}

	function selectDeathPlace(place: PlaceEntry) {
		deathPlace = place.full_name;
		showDeathPlaceDropdown = false;
		deathPlaceHighlight = -1;
		deathPlaceSuggestions = [];
	}

	function handleBirthPlaceKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			showBirthPlaceDropdown = false;
			birthPlaceHighlight = -1;
			return;
		}
		if (!showBirthPlaceDropdown || birthPlaceSuggestions.length === 0) return;
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			birthPlaceHighlight = (birthPlaceHighlight + 1) % birthPlaceSuggestions.length;
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			birthPlaceHighlight =
				birthPlaceHighlight <= 0 ? birthPlaceSuggestions.length - 1 : birthPlaceHighlight - 1;
		} else if (e.key === 'Enter' && birthPlaceHighlight >= 0) {
			e.preventDefault();
			selectBirthPlace(birthPlaceSuggestions[birthPlaceHighlight]);
		}
	}

	function handleDeathPlaceKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			showDeathPlaceDropdown = false;
			deathPlaceHighlight = -1;
			return;
		}
		if (!showDeathPlaceDropdown || deathPlaceSuggestions.length === 0) return;
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			deathPlaceHighlight = (deathPlaceHighlight + 1) % deathPlaceSuggestions.length;
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			deathPlaceHighlight =
				deathPlaceHighlight <= 0 ? deathPlaceSuggestions.length - 1 : deathPlaceHighlight - 1;
		} else if (e.key === 'Enter' && deathPlaceHighlight >= 0) {
			e.preventDefault();
			selectDeathPlace(deathPlaceSuggestions[deathPlaceHighlight]);
		}
	}

	function buildSearchParams(c: Criteria) {
		const params: Parameters<typeof api.searchPersons>[0] = {};

		if (c.q.trim()) params.q = c.q.trim();
		if (c.fuzzy) params.fuzzy = true;
		if (c.soundex) params.soundex = true;
		const isYear = (v: string) => /^\d{1,4}$/.test(v);
		if (isYear(c.birth_from.trim())) params.birth_date_from = `${c.birth_from.trim()}-01-01`;
		if (isYear(c.birth_to.trim())) params.birth_date_to = `${c.birth_to.trim()}-12-31`;
		if (isYear(c.death_from.trim())) params.death_date_from = `${c.death_from.trim()}-01-01`;
		if (isYear(c.death_to.trim())) params.death_date_to = `${c.death_to.trim()}-12-31`;
		if (c.birth_place.trim()) params.birth_place = c.birth_place.trim();
		if (c.death_place.trim()) params.death_place = c.death_place.trim();
		params.sort = sort;
		params.order = order;

		return params;
	}

	// Back/Forward can start searches faster than they finish: only the latest one may land.
	let searchSeq = 0;
	// The criteria `results` were fetched for, so Load more fetches only the next page.
	let resultsKey = '';

	// Fetches the first `limit` matches, in pages of at most API_MAX_LIMIT. When
	// only `limit` grew (Load more), the results already shown are kept.
	async function performSearch() {
		if (!submitted || !hasCriteria(submitted)) return;

		const seq = ++searchSeq;
		loading = true;
		error = null;
		searched = true;
		const params = buildSearchParams(submitted);
		const key = JSON.stringify(params);
		let items = key === resultsKey && results.length < Math.min(limit, total) ? results : [];
		let matches = total;
		try {
			while (true) {
				const request = { ...params, limit: Math.min(limit - items.length, API_MAX_LIMIT) };
				if (items.length > 0) request.offset = items.length;
				const page = await api.searchPersons(request);
				if (seq !== searchSeq) return;
				items = [...items, ...page.items];
				matches = page.total;
				// Stop at a short page (no more matches) or once `limit` rows, or every
				// match, are shown. Each full page adds rows, so the loop ends.
				if (page.items.length < request.limit || items.length >= Math.min(limit, matches)) break;
			}
			results = items;
			total = matches;
			resultsKey = key;
		} catch (e) {
			if (seq !== searchSeq) return;
			const apiError = e as { message?: string };
			error = apiError.message || 'Search failed. Please try again.';
			results = [];
			total = 0;
			resultsKey = '';
		} finally {
			if (seq === searchSeq) loading = false;
		}
	}

	function newSearch() {
		if (!hasAnyCriteria) return;
		limit = DEFAULTS.limit;
		navigate(formQuery(), true);
	}

	function handleFormSubmit(e: Event) {
		e.preventDefault();
		newSearch();
	}

	function handleNameKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			newSearch();
		}
	}

	// Choosing a sort resets the order to its natural direction, as /persons does.
	function handleSortChange(e: Event) {
		const select = e.target as HTMLSelectElement;
		sort = select.value as typeof sort;
		order = naturalOrder(sort);
		if (searched) navigate({ sort, order }, false);
	}

	function handleOrderToggle() {
		order = order === 'asc' ? 'desc' : 'asc';
		if (searched) navigate({ order }, false);
	}

	function clearAll() {
		query = '';
		fuzzy = false;
		soundex = false;
		birthYearFrom = '';
		birthYearTo = '';
		deathYearFrom = '';
		deathYearTo = '';
		birthPlace = '';
		deathPlace = '';
		sort = DEFAULTS.sort;
		order = naturalOrder(sort);
		results = [];
		total = 0;
		searched = false;
		limit = DEFAULTS.limit;
		error = null;
		navigate(formQuery(), false);
	}

	function loadMore() {
		limit += PAGE_SIZE;
		navigate({ limit }, false);
	}

	function scoreColor(score: number | undefined): string {
		if (score === undefined) return 'score-low';
		if (score > 0.8) return 'score-high';
		if (score >= 0.5) return 'score-medium';
		return 'score-low';
	}

	function scoreLabel(score: number | undefined): string {
		if (score === undefined) return '\u2014';
		return `${Math.round(score * 100)}%`;
	}
</script>

<svelte:head>
	<title>Advanced Search | My Family</title>
</svelte:head>

<div class="search-page">
	<PageHeader title="Advanced Search" description="Search people by name, dates, and places" />

	<Card class="mb-8">
		<CardContent>
			<form onsubmit={handleFormSubmit}>
				<!-- Name query -->
				<div class="form-section">
					<label class="field-label" for="search-query">Name</label>
					<input
						id="search-query"
						type="text"
						bind:value={query}
						onkeydown={handleNameKeydown}
						placeholder="Name (e.g., Smith, John Smith)"
						class="name-input"
					/>
				</div>

				<!-- Toggle buttons -->
				<div class="toggle-row">
					<button
						type="button"
						class="pill-toggle"
						class:active={fuzzy}
						onclick={() => (fuzzy = !fuzzy)}
						aria-pressed={fuzzy}
						title={fuzzy ? 'Fuzzy matching enabled' : 'Enable fuzzy matching'}
					>
						<span class="toggle-icon">~</span>
						Fuzzy
					</button>
					<button
						type="button"
						class="pill-toggle"
						class:active={soundex}
						onclick={() => (soundex = !soundex)}
						aria-pressed={soundex}
						title={soundex ? 'Phonetic matching enabled' : 'Enable phonetic matching'}
					>
						Phonetic
					</button>
				</div>

				<!-- Date ranges -->
				<div class="form-section">
					<div class="date-grid">
						<div class="date-group">
							<span class="field-label">Birth date</span>
							<div class="date-range">
								<label class="date-label">
									From
									<input
										type="text"
										bind:value={birthYearFrom}
										inputmode="numeric"
										pattern="[0-9]*"
										placeholder="YYYY"
										class="year-input"
										maxlength={4}
									/>
								</label>
								<label class="date-label">
									To
									<input
										type="text"
										bind:value={birthYearTo}
										inputmode="numeric"
										pattern="[0-9]*"
										placeholder="YYYY"
										class="year-input"
										maxlength={4}
									/>
								</label>
							</div>
						</div>
						<div class="date-group">
							<span class="field-label">Death date</span>
							<div class="date-range">
								<label class="date-label">
									From
									<input
										type="text"
										bind:value={deathYearFrom}
										inputmode="numeric"
										pattern="[0-9]*"
										placeholder="YYYY"
										class="year-input"
										maxlength={4}
									/>
								</label>
								<label class="date-label">
									To
									<input
										type="text"
										bind:value={deathYearTo}
										inputmode="numeric"
										pattern="[0-9]*"
										placeholder="YYYY"
										class="year-input"
										maxlength={4}
									/>
								</label>
							</div>
						</div>
					</div>
				</div>

				<!-- Place filters -->
				<div class="form-section">
					<div class="place-grid">
						<div class="place-field">
							<label class="field-label" for="birth-place-input">Birth place</label>
							<div class="place-wrapper">
								<input
									id="birth-place-input"
									type="text"
									bind:value={birthPlace}
									onfocus={() => {
										if (birthPlaceSuggestions.length > 0)
											showBirthPlaceDropdown = true;
									}}
									onblur={() => {
										showBirthPlaceDropdown = false;
										birthPlaceHighlight = -1;
									}}
									onkeydown={handleBirthPlaceKeydown}
									placeholder="e.g., Springfield, IL"
									role="combobox"
									aria-expanded={showBirthPlaceDropdown}
									aria-haspopup="listbox"
									aria-controls="birth-place-listbox"
									aria-autocomplete="list"
									aria-activedescendant={birthPlaceHighlight >= 0
										? `bp-option-${birthPlaceHighlight}`
										: undefined}
									autocomplete="off"
								/>
								{#if showBirthPlaceDropdown && birthPlaceSuggestions.length > 0}
									<!-- svelte-ignore a11y_interactive_supports_focus -->
									<div
										class="place-dropdown"
										role="listbox"
										id="birth-place-listbox"
										aria-label="Birth place suggestions"
										onmousedown={(e) => e.preventDefault()}
									>
										{#each birthPlaceSuggestions as place, i}
											<button
												type="button"
												id="bp-option-{i}"
												class="place-option"
												class:highlighted={i === birthPlaceHighlight}
												onclick={() => selectBirthPlace(place)}
												role="option"
												aria-selected={i === birthPlaceHighlight}
											>
												<span class="place-name">{place.full_name}</span>
												<span class="place-count">({place.count})</span>
											</button>
										{/each}
									</div>
								{/if}
							</div>
						</div>
						<div class="place-field">
							<label class="field-label" for="death-place-input">Death place</label>
							<div class="place-wrapper">
								<input
									id="death-place-input"
									type="text"
									bind:value={deathPlace}
									onfocus={() => {
										if (deathPlaceSuggestions.length > 0)
											showDeathPlaceDropdown = true;
									}}
									onblur={() => {
										showDeathPlaceDropdown = false;
										deathPlaceHighlight = -1;
									}}
									onkeydown={handleDeathPlaceKeydown}
									placeholder="e.g., Springfield, IL"
									role="combobox"
									aria-expanded={showDeathPlaceDropdown}
									aria-haspopup="listbox"
									aria-controls="death-place-listbox"
									aria-autocomplete="list"
									aria-activedescendant={deathPlaceHighlight >= 0
										? `dp-option-${deathPlaceHighlight}`
										: undefined}
									autocomplete="off"
								/>
								{#if showDeathPlaceDropdown && deathPlaceSuggestions.length > 0}
									<!-- svelte-ignore a11y_interactive_supports_focus -->
									<div
										class="place-dropdown"
										role="listbox"
										id="death-place-listbox"
										aria-label="Death place suggestions"
										onmousedown={(e) => e.preventDefault()}
									>
										{#each deathPlaceSuggestions as place, i}
											<button
												type="button"
												id="dp-option-{i}"
												class="place-option"
												class:highlighted={i === deathPlaceHighlight}
												onclick={() => selectDeathPlace(place)}
												role="option"
												aria-selected={i === deathPlaceHighlight}
											>
												<span class="place-name">{place.full_name}</span>
												<span class="place-count">({place.count})</span>
											</button>
										{/each}
									</div>
								{/if}
							</div>
						</div>
					</div>
				</div>

				<!-- Action buttons -->
				<div class="form-actions">
					<Button type="submit" disabled={!hasAnyCriteria || loading}>
						{loading ? 'Searching...' : 'Search'}
					</Button>
					<Button variant="outline" onclick={clearAll}>Clear All</Button>
				</div>
			</form>
		</CardContent>
	</Card>

	<!-- Results section -->
	{#if searched}
		<Card>
			<CardContent>
				<!-- Sort controls and result count -->
				<div class="results-header">
					<div class="results-info">
						<!-- One element whose text changes: a live region inserted together
						     with its text is often not announced. -->
						<span class="results-count" aria-live="polite"
							>{loading ? 'Searching...' : error ? '' : `Showing ${results.length} of ${total} results`}</span
						>
						{#if soundex}
							<span class="mode-badge">Phonetic</span>
						{/if}
					</div>
					<div class="sort-controls">
						<label class="sort-label">
							Sort by:
							<select value={sort} onchange={handleSortChange}>
								<option value="relevance">Relevance</option>
								<option value="name">Name</option>
								<option value="birth_date">Birth Date</option>
								<option value="death_date">Death Date</option>
							</select>
						</label>
						<button
							class="order-btn"
							onclick={handleOrderToggle}
							title="Toggle sort order ({order === 'asc' ? 'ascending' : 'descending'})"
						>
							{#if order === 'asc'}
								<svg
									viewBox="0 0 24 24"
									fill="none"
									stroke="currentColor"
									stroke-width="2"
								>
									<path d="M12 5v14M5 12l7-7 7 7" />
								</svg>
							{:else}
								<svg
									viewBox="0 0 24 24"
									fill="none"
									stroke="currentColor"
									stroke-width="2"
								>
									<path d="M12 19V5M5 12l7 7 7-7" />
								</svg>
							{/if}
						</button>
					</div>
				</div>

				{#if error}
					<ErrorState message={error} onRetry={performSearch} />
				{:else if !loading && results.length === 0}
					<EmptyState
						message="No results found."
						description="Try adjusting your search criteria."
					/>
				{:else if !loading}
					<!-- Desktop table -->
					<div class="results-table-wrapper">
						<table class="results-table">
							<thead>
								<tr>
									<th>Name</th>
									<th>Birth</th>
									<th>Death</th>
									<th>Score</th>
								</tr>
							</thead>
							<tbody>
								{#each results as person}
									<tr>
										<td>
											<span class="name-cell">
												<ProfilePhoto mediaId={person.profile_photo_id} gender={person.gender} size="sm" />
												<a href="/persons/{person.id}" class="person-link">
													{formatPersonName(person)}
												</a>
												<PrivacyBadges living={person.living} private={person.private} />
											</span>
										</td>
										<td class="date-cell">{formatGenDate(person.birth_date)}</td>
										<td class="date-cell">{formatGenDate(person.death_date)}</td>
										<td class="score-cell">
											<span class="score-badge {scoreColor(person.score)}"
												>{scoreLabel(person.score)}</span
											>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>

					<!-- Mobile cards -->
					<div class="results-cards">
						{#each results as person}
							<a href="/persons/{person.id}" class="result-card" data-slot="card-link">
								<div class="result-card-top">
									<span class="result-card-name">
										<ProfilePhoto mediaId={person.profile_photo_id} gender={person.gender} size="sm" />
										{formatPersonName(person)}
										<PrivacyBadges living={person.living} private={person.private} />
									</span>
									<span class="score-badge {scoreColor(person.score)}"
										>{scoreLabel(person.score)}</span
									>
								</div>
								<span class="result-card-lifespan"
									>{formatLifespan(person)}</span
								>
							</a>
						{/each}
					</div>

					<!-- Load more -->
					{#if results.length < total}
						<div class="load-more">
							<Button variant="outline" onclick={loadMore} disabled={loading}>
								Load more
							</Button>
						</div>
					{/if}
				{/if}
			</CardContent>
		</Card>
	{/if}
</div>

<style>
	.search-page {
		max-width: var(--page-width-list);
		margin: 0 auto;
		padding: 1.5rem;
	}

	.form-section {
		margin-bottom: 1.25rem;
	}

	.field-label {
		display: block;
		font-size: 0.875rem;
		font-weight: 500;
		color: #475569;
		margin-bottom: 0.375rem;
	}

	.name-input {
		width: 100%;
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.name-input:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	/* Toggle buttons */
	.toggle-row {
		display: flex;
		gap: 0.5rem;
		margin-bottom: 1.25rem;
	}

	.pill-toggle {
		display: inline-flex;
		align-items: center;
		gap: 0.375rem;
		padding: 0.375rem 0.875rem;
		border: 1px solid #e2e8f0;
		border-radius: 9999px;
		background: white;
		color: var(--color-text-muted);
		font-size: 0.8125rem;
		font-weight: 500;
		cursor: pointer;
		transition: all 0.15s;
	}

	.pill-toggle:hover {
		background: #f1f5f9;
		border-color: #cbd5e1;
	}

	.pill-toggle.active {
		background: var(--color-action);
		border-color: var(--color-action);
		color: white;
	}

	.toggle-icon {
		font-weight: 700;
		font-size: 0.9375rem;
	}

	/* Date ranges */
	.date-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(20rem, 100%), 1fr));
		gap: 1rem;
	}

	.date-group {
		display: flex;
		flex-direction: column;
	}

	.date-range {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
	}

	.date-label {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	.year-input {
		width: 5.5rem;
		padding: 0.5rem 0.625rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
		text-align: center;
	}

	.year-input:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	/* Place filters */
	.place-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(20rem, 100%), 1fr));
		gap: 1rem;
	}

	.place-field {
		display: flex;
		flex-direction: column;
	}

	.place-wrapper {
		position: relative;
	}

	.place-wrapper input {
		width: 100%;
		padding: 0.625rem 0.75rem;
		border: 1px solid #e2e8f0;
		border-radius: 6px;
		font-size: 0.875rem;
	}

	.place-wrapper input:focus {
		outline: none;
		border-color: #3b82f6;
		box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
	}

	.place-dropdown {
		position: absolute;
		top: calc(100% + 4px);
		left: 0;
		right: 0;
		background: white;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
		z-index: 100;
		max-height: 200px;
		overflow-y: auto;
	}

	.place-option {
		display: flex;
		justify-content: space-between;
		align-items: center;
		width: 100%;
		padding: 0.5rem 0.75rem;
		border: none;
		background: none;
		cursor: pointer;
		text-align: left;
		font-size: 0.8125rem;
		transition: background 0.15s;
	}

	.place-option:hover,
	.place-option.highlighted {
		background: #f1f5f9;
	}

	.place-option.highlighted {
		outline: 2px solid var(--color-focus-ring);
		outline-offset: -2px;
	}

	.place-option:first-child {
		border-radius: 8px 8px 0 0;
	}

	.place-option:last-child {
		border-radius: 0 0 8px 8px;
	}

	.place-option:only-child {
		border-radius: 8px;
	}

	.place-name {
		color: #1e293b;
	}

	.place-count {
		color: var(--color-text-muted);
		font-size: 0.75rem;
	}

	/* Action buttons */
	.form-actions {
		display: flex;
		gap: 0.75rem;
		margin-top: 1.5rem;
		padding-top: 1rem;
		border-top: 1px solid #e2e8f0;
	}

	/* Results */
	.results-header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 1rem;
		flex-wrap: wrap;
		gap: 0.75rem;
	}

	.results-info {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.results-count {
		font-size: 0.875rem;
		color: var(--color-text-muted);
	}

	.mode-badge {
		display: inline-flex;
		align-items: center;
		padding: 0.125rem 0.5rem;
		border-radius: 9999px;
		font-size: 0.6875rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.025em;
		background: #eff6ff;
		color: var(--color-link);
	}

	.sort-controls {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.sort-label {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.875rem;
		color: #475569;
	}

	.sort-label select {
		padding: 0.375rem 0.75rem;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		background: white;
		font-size: 0.875rem;
	}

	.order-btn {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 2.25rem;
		height: 2.25rem;
		border: 1px solid #cbd5e1;
		border-radius: 6px;
		background: white;
		cursor: pointer;
	}

	.order-btn:hover {
		background: #f1f5f9;
	}

	.order-btn svg {
		width: 1rem;
		height: 1rem;
		color: #64748b;
	}

	.error-message {
		padding: 0.75rem;
		background: #fef2f2;
		border: 1px solid #fecaca;
		border-radius: 6px;
		color: #b91c1c;
		font-size: 0.875rem;
	}

	/* Results table (desktop) */
	.results-table-wrapper {
		display: block;
		overflow-x: auto;
	}

	.results-table {
		width: 100%;
		border-collapse: collapse;
	}

	.results-table th {
		text-align: left;
		padding: 0.625rem 0.75rem;
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
		border-bottom: 2px solid #e2e8f0;
	}

	.results-table td {
		padding: 0.75rem;
		font-size: 0.875rem;
		border-bottom: 1px solid #f1f5f9;
		color: #475569;
	}

	.results-table tr:hover {
		background: #fafafa;
	}

	.person-link {
		color: #1e293b;
		text-decoration: none;
		font-weight: 500;
	}

	.person-link:hover {
		color: var(--color-link);
	}

	.date-cell {
		white-space: nowrap;
	}

	.score-cell {
		white-space: nowrap;
	}

	.score-badge {
		display: inline-flex;
		align-items: center;
		padding: 0.125rem 0.5rem;
		border-radius: 9999px;
		font-size: 0.75rem;
		font-weight: 600;
	}

	.score-high {
		background: #dcfce7;
		color: #15803d;
	}

	.score-medium {
		background: #fef3c7;
		color: #b45309;
	}

	.score-low {
		background: #f1f5f9;
		color: var(--color-text-muted);
	}

	/* Results cards (mobile) */
	.results-cards {
		display: none;
	}

	.result-card {
		display: block;
		padding: 0.875rem;
		border: 1px solid #e2e8f0;
		border-radius: 8px;
		text-decoration: none;
		transition: all 0.15s;
	}

	.result-card:hover {
		border-color: #cbd5e1;
		box-shadow: 0 2px 4px rgba(0, 0, 0, 0.05);
	}

	.result-card-top {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 0.25rem;
	}

	.name-cell {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
	}

	.result-card-name {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		font-weight: 500;
		color: #1e293b;
		font-size: 0.875rem;
	}

	.result-card-lifespan {
		font-size: 0.8125rem;
		color: var(--color-text-muted);
	}

	/* Load more */
	.load-more {
		display: flex;
		justify-content: center;
		margin-top: 1.25rem;
		padding-top: 1rem;
		border-top: 1px solid #f1f5f9;
	}

	/* Responsive */
	@media (max-width: 640px) {
		.search-page {
			padding: 1rem;
		}

		.form-actions {
			flex-direction: column;
		}

		.results-table-wrapper {
			display: none;
		}

		.results-cards {
			display: flex;
			flex-direction: column;
			gap: 0.5rem;
		}

		.results-header {
			flex-direction: column;
			align-items: flex-start;
		}

		.sort-controls {
			width: 100%;
		}

		.place-dropdown {
			width: 100%;
		}
	}
</style>
