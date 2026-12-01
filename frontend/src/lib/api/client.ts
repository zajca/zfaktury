// API client for ZFaktury backend

// --- Domain Types ---

export interface Contact {
	id: number;
	type: 'company' | 'individual';
	name: string;
	ico: string;
	dic: string;
	street: string;
	city: string;
	zip: string;
	country: string;
	email: string;
	phone: string;
	web: string;
	bank_account: string;
	bank_code: string;
	iban: string;
	swift: string;
	payment_terms_days: number;
	tags: string;
	notes: string;
	is_favorite: boolean;
	vat_unreliable_at: string | null;
	created_at: string;
	updated_at: string;
}

export interface InvoiceItem {
	id: number;
	invoice_id: number;
	description: string;
	quantity: number;
	unit: string;
	unit_price: number;
	vat_rate_percent: number;
	vat_amount: number;
	total_amount: number;
	sort_order: number;
}

export interface Invoice {
	id: number;
	sequence_id: number;
	invoice_number: string;
	type: 'regular' | 'proforma' | 'credit_note';
	status: 'draft' | 'sent' | 'paid' | 'overdue' | 'cancelled';
	issue_date: string;
	due_date: string;
	delivery_date: string;
	variable_symbol: string;
	constant_symbol: string;
	customer_id: number;
	customer?: Contact;
	currency_code: string;
	exchange_rate: number;
	payment_method: string;
	bank_account: string;
	bank_code: string;
	iban: string;
	swift: string;
	subtotal_amount: number;
	vat_amount: number;
	total_amount: number;
	paid_amount: number;
	notes: string;
	internal_notes: string;
	related_invoice_id?: number;
	relation_type?: string;
	related_invoices?: RelatedInvoice[];
	sent_at?: string;
	paid_at?: string;
	items: InvoiceItem[];
	created_at: string;
	updated_at: string;
}

export interface RelatedInvoice {
	id: number;
	invoice_number: string;
	type: string;
	relation_type: string;
}

export interface ExpenseItem {
	id: number;
	expense_id: number;
	description: string;
	quantity: number;
	unit: string;
	unit_price: number;
	vat_rate_percent: number;
	vat_amount: number;
	total_amount: number;
	sort_order: number;
}

export interface Expense {
	id: number;
	vendor_id?: number;
	vendor?: Contact;
	expense_number: string;
	category: string;
	description: string;
	issue_date: string;
	amount: number;
	currency_code: string;
	exchange_rate: number;
	vat_rate_percent: number;
	vat_amount: number;
	is_tax_deductible: boolean;
	business_percent: number;
	payment_method: string;
	document_path?: string;
	notes: string;
	tax_reviewed_at?: string;
	items?: ExpenseItem[];
	created_at: string;
	updated_at: string;
}

export interface ExpenseDocument {
	id: number;
	expense_id: number;
	filename: string;
	content_type: string;
	size: number;
	created_at: string;
}

// --- Invoice Sequence Types ---

export interface InvoiceSequence {
	id: number;
	prefix: string;
	next_number: number;
	year: number;
	format_pattern: string;
	preview: string;
}

// --- Expense Category Types ---

export interface ExpenseCategory {
	id: number;
	key: string;
	label_cs: string;
	label_en: string;
	color: string;
	sort_order: number;
	is_default: boolean;
	created_at: string;
}

export interface ListResponse<T> {
	data: T[];
	total: number;
	limit: number;
	offset: number;
}

export interface AresResult {
	ico: string;
	dic: string;
	name: string;
	street: string;
	city: string;
	zip: string;
	country: string;
}

// --- Recurring Invoice Types ---

export interface RecurringInvoiceItem {
	id: number;
	recurring_invoice_id: number;
	description: string;
	quantity: number;
	unit: string;
	unit_price: number;
	vat_rate_percent: number;
	sort_order: number;
}

export interface RecurringInvoice {
	id: number;
	name: string;
	customer_id: number;
	customer?: Contact;
	frequency: 'weekly' | 'monthly' | 'quarterly' | 'yearly';
	next_issue_date: string;
	end_date?: string;
	currency_code: string;
	exchange_rate: number;
	payment_method: string;
	bank_account: string;
	bank_code: string;
	iban: string;
	swift: string;
	constant_symbol: string;
	notes: string;
	is_active: boolean;
	items: RecurringInvoiceItem[];
	created_at: string;
	updated_at: string;
}

// --- Recurring Expense Types ---

export interface RecurringExpense {
	id: number;
	name: string;
	vendor_id?: number;
	vendor?: Contact;
	category: string;
	description: string;
	amount: number;
	currency_code: string;
	exchange_rate: number;
	vat_rate_percent: number;
	vat_amount: number;
	is_tax_deductible: boolean;
	business_percent: number;
	payment_method: string;
	notes: string;
	frequency: 'weekly' | 'monthly' | 'quarterly' | 'yearly';
	next_issue_date: string;
	end_date?: string;
	is_active: boolean;
	created_at: string;
	updated_at: string;
}

// --- OCR Types ---

export interface OCRItem {
	description: string;
	quantity: number;
	unit_price: number;
	vat_rate_percent: number;
	total_amount: number;
}

export interface OCRResult {
	vendor_name: string;
	vendor_ico: string;
	vendor_dic: string;
	invoice_number: string;
	issue_date: string;
	due_date: string;
	total_amount: number;
	vat_amount: number;
	vat_rate_percent: number;
	currency_code: string;
	description: string;
	items: OCRItem[];
	confidence: number;
}

// --- Settings Types ---

export interface Settings {
	[key: string]: string;
}

// --- API Error ---

// --- Tax Period ---

export interface TaxPeriod {
	year: number;
	month: number;
	quarter: number;
}

export class ApiError extends Error {
	constructor(
		public status: number,
		public statusText: string,
		public body?: unknown
	) {
		const detail =
			body &&
			typeof body === 'object' &&
			'error' in body &&
			typeof (body as Record<string, unknown>).error === 'string'
				? (body as Record<string, string>).error
				: null;
		super(detail ?? `API Error ${status}: ${statusText}`);
		this.name = 'ApiError';
	}
}

// --- Fetch Wrapper ---

const API_BASE = '/api/v1';

export async function request<T>(path: string, options?: RequestInit): Promise<T> {
	const url = `${API_BASE}${path}`;
	const headers: Record<string, string> = {
		'Content-Type': 'application/json',
		...(options?.headers as Record<string, string>)
	};

	const response = await fetch(url, {
		...options,
		headers
	});

	if (!response.ok) {
		let body: unknown;
		try {
			body = await response.json();
		} catch {
			// response body is not JSON
		}
		throw new ApiError(response.status, response.statusText, body);
	}

	if (response.status === 204) {
		return undefined as T;
	}

	return response.json();
}

export function get<T>(path: string): Promise<T> {
	return request<T>(path, { method: 'GET' });
}

export function post<T>(path: string, body?: unknown): Promise<T> {
	return request<T>(path, {
		method: 'POST',
		body: body != null ? JSON.stringify(body) : undefined
	});
}

export function put<T>(path: string, body: unknown): Promise<T> {
	return request<T>(path, { method: 'PUT', body: JSON.stringify(body) });
}

export function del<T>(path: string): Promise<T> {
	return request<T>(path, { method: 'DELETE' });
}

// --- Contacts API ---

export const contactsApi = {
	list(params?: { limit?: number; offset?: number; search?: string }) {
		const query = new URLSearchParams();
		if (params?.limit) query.set('limit', String(params.limit));
		if (params?.offset) query.set('offset', String(params.offset));
		if (params?.search) query.set('search', params.search);
		const qs = query.toString();
		return get<ListResponse<Contact>>(`/contacts${qs ? `?${qs}` : ''}`);
	},

	getById(id: number) {
		return get<Contact>(`/contacts/${id}`);
	},

	create(data: Partial<Contact>) {
		return post<Contact>('/contacts', data);
	},

	update(id: number, data: Partial<Contact>) {
		return put<Contact>(`/contacts/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/contacts/${id}`);
	},

	lookupAres(ico: string) {
		return get<AresResult>(`/contacts/ares/${ico}`);
	},

	// Returns the existing local contact that matches the given ICO exactly,
	// or null if no such contact exists.
	async findByIco(ico: string): Promise<Contact | null> {
		try {
			return await get<Contact>(`/contacts/by-ico/${encodeURIComponent(ico)}`);
		} catch (e) {
			if (e instanceof ApiError && e.status === 404) return null;
			throw e;
		}
	}
};

// --- Invoices API ---

export const invoicesApi = {
	list(params?: {
		limit?: number;
		offset?: number;
		search?: string;
		status?: string;
		type?: string;
	}) {
		const query = new URLSearchParams();
		if (params?.limit) query.set('limit', String(params.limit));
		if (params?.offset) query.set('offset', String(params.offset));
		if (params?.search) query.set('search', params.search);
		if (params?.status) query.set('status', params.status);
		if (params?.type) query.set('type', params.type);
		const qs = query.toString();
		return get<ListResponse<Invoice>>(`/invoices${qs ? `?${qs}` : ''}`);
	},

	getById(id: number) {
		return get<Invoice>(`/invoices/${id}`);
	},

	create(data: Partial<Invoice>) {
		return post<Invoice>('/invoices', data);
	},

	update(id: number, data: Partial<Invoice>) {
		return put<Invoice>(`/invoices/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/invoices/${id}`);
	},

	send(id: number) {
		return post<Invoice>(`/invoices/${id}/send`, {});
	},

	markPaid(id: number, amount?: number, paidAt?: string) {
		return post<Invoice>(`/invoices/${id}/mark-paid`, { amount, paid_at: paidAt });
	},

	duplicate(id: number) {
		return post<Invoice>(`/invoices/${id}/duplicate`, {});
	},

	settle(id: number) {
		return post<Invoice>(`/invoices/${id}/settle`, {});
	},

	createCreditNote(id: number, data: CreditNoteRequest) {
		return post<Invoice>(`/invoices/${id}/credit-note`, data);
	},

	getPdfUrl(id: number): string {
		return `${API_BASE}/invoices/${id}/pdf`;
	},

	getQrUrl(id: number): string {
		return `${API_BASE}/invoices/${id}/qr`;
	},

	getIsdocUrl(id: number): string {
		return `${API_BASE}/invoices/${id}/isdoc`;
	},

	sendEmail(
		id: number,
		data: { to: string; subject: string; body: string; attach_pdf: boolean; attach_isdoc: boolean }
	) {
		return post<SendEmailResult>(`/invoices/${id}/send-email`, data);
	},

	async exportIsdocBatch(invoiceIds: number[]): Promise<Blob> {
		const url = `${API_BASE}/invoices/export/isdoc`;
		const response = await fetch(url, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ invoice_ids: invoiceIds })
		});

		if (!response.ok) {
			throw new ApiError(response.status, response.statusText);
		}

		return response.blob();
	}
};

// --- Email Defaults API ---

export interface EmailDefaults {
	attach_pdf: boolean;
	attach_isdoc: boolean;
	subject: string;
	body: string;
}

// SendEmailResult is the answer of POST /invoices/{id}/send-email. A warning
// means the message went out but not everything about the send succeeded.
export interface SendEmailResult {
	status: string;
	warnings?: string[];
}

// EmailSentStatusNotUpdatedCode is the code of the 500 answer when the email
// went out but the invoice could not be marked as sent. The client must not
// resend.
export const EmailSentStatusNotUpdatedCode = 'email_sent_status_not_updated';

// EmailSentStatusNotUpdatedBody is that 500 body. It carries the same warning
// codes as SendEmailResult, so a refused blind copy is not lost when the status
// update fails. Warnings is absent when every recipient got the message.
export interface EmailSentStatusNotUpdatedBody {
	error: string;
	code: string;
	warnings?: string[];
}

// EmailBccCopyFailedWarning is the warning the backend returns when the relay
// refused a configured blind copy, so the invoice itself still went out.
export const EmailBccCopyFailedWarning = 'bcc_copy_failed';

export const emailApi = {
	getDefaults(invoiceNumber: string) {
		const query = new URLSearchParams({ invoice_number: invoiceNumber });
		return get<EmailDefaults>(`/email/defaults?${query.toString()}`);
	}
};

// --- Expenses API ---

export const expensesApi = {
	list(params?: {
		limit?: number;
		offset?: number;
		search?: string;
		date_from?: string;
		date_to?: string;
		tax_reviewed?: string;
	}) {
		const query = new URLSearchParams();
		if (params?.limit) query.set('limit', String(params.limit));
		if (params?.offset) query.set('offset', String(params.offset));
		if (params?.search) query.set('search', params.search);
		if (params?.date_from) query.set('date_from', params.date_from);
		if (params?.date_to) query.set('date_to', params.date_to);
		if (params?.tax_reviewed) query.set('tax_reviewed', params.tax_reviewed);
		const qs = query.toString();
		return get<ListResponse<Expense>>(`/expenses${qs ? `?${qs}` : ''}`);
	},

	getById(id: number) {
		return get<Expense>(`/expenses/${id}`);
	},

	create(data: Partial<Expense>) {
		return post<Expense>('/expenses', data);
	},

	update(id: number, data: Partial<Expense>) {
		return put<Expense>(`/expenses/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/expenses/${id}`);
	},

	markTaxReviewed(ids: number[]) {
		return post<void>('/expenses/review', { ids });
	},

	unmarkTaxReviewed(ids: number[]) {
		return post<void>('/expenses/unreview', { ids });
	}
};

// --- Invoice Sequences API ---

export const sequencesApi = {
	list() {
		return get<InvoiceSequence[]>('/invoice-sequences');
	},

	getById(id: number) {
		return get<InvoiceSequence>(`/invoice-sequences/${id}`);
	},

	create(data: Partial<InvoiceSequence>) {
		return post<InvoiceSequence>('/invoice-sequences', data);
	},

	update(id: number, data: Partial<InvoiceSequence>) {
		return put<InvoiceSequence>(`/invoice-sequences/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/invoice-sequences/${id}`);
	}
};

// --- Expense Categories API ---

export const categoriesApi = {
	list() {
		return get<ExpenseCategory[]>('/expense-categories');
	},

	create(data: Partial<ExpenseCategory>) {
		return post<ExpenseCategory>('/expense-categories', data);
	},

	update(id: number, data: Partial<ExpenseCategory>) {
		return put<ExpenseCategory>(`/expense-categories/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/expense-categories/${id}`);
	}
};

// --- Documents API ---

export const documentsApi = {
	listByExpense(expenseId: number) {
		return get<ExpenseDocument[]>(`/expenses/${expenseId}/documents`);
	},

	getById(id: number) {
		return get<ExpenseDocument>(`/documents/${id}`);
	},

	async upload(expenseId: number, file: File): Promise<ExpenseDocument> {
		const formData = new FormData();
		formData.append('file', file);
		const url = `${API_BASE}/expenses/${expenseId}/documents`;
		const response = await fetch(url, { method: 'POST', body: formData });
		if (!response.ok) {
			let body: unknown;
			try {
				body = await response.json();
			} catch {
				/* ignore */
			}
			throw new ApiError(response.status, response.statusText, body);
		}
		return response.json();
	},

	getDownloadUrl(id: number): string {
		return `${API_BASE}/documents/${id}/download`;
	},

	delete(id: number) {
		return del<void>(`/documents/${id}`);
	}
};

// --- Settings API ---

export const settingsApi = {
	getAll() {
		return get<Settings>('/settings');
	},

	update(settings: Settings) {
		return put<Settings>('/settings', settings);
	}
};

// --- Data box (ISDS) credentials API ---

export type ISDSEnvironment = 'test' | 'production';

/** What is stored for one environment. The password is never returned. */
export interface ISDSCredentialsStatus {
	configured: boolean;
	username: string;
}

export type ISDSCredentialsOverview = Record<ISDSEnvironment, ISDSCredentialsStatus>;

// State-changing calls carry this header; the server rejects them without it.
const ISDS_CONFIRM_HEADERS = { 'X-ZFaktury-Confirm': '1' };

export const isdsCredentialsApi = {
	get() {
		return get<ISDSCredentialsOverview>('/settings/isds-credentials');
	},

	save(data: { environment: ISDSEnvironment; username: string; password: string }) {
		return request<ISDSCredentialsStatus>('/settings/isds-credentials', {
			method: 'PUT',
			body: JSON.stringify(data),
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	remove(environment: ISDSEnvironment) {
		const query = new URLSearchParams({ environment });
		return request<void>(`/settings/isds-credentials?${query.toString()}`, {
			method: 'DELETE',
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	/** Logs in to the data box once and reports the box and the rights of the stored login. */
	test(environment: ISDSEnvironment) {
		return request<ISDSLoginTestResult>('/settings/isds-credentials/test', {
			method: 'POST',
			body: JSON.stringify({ environment }),
			headers: ISDS_CONFIRM_HEADERS
		});
	}
};

/** Result of a login test. It carries no username and no password. */
export interface ISDSLoginTestResult {
	boxId: string;
	boxType: string;
	ownerName: string;
	canCreateAndSend: boolean;
	/** True when the login may read delivered messages (delivery by login). */
	canReadMessages: boolean;
	/** Czech warning, set when the login may read messages or may not send. */
	warning?: string;
}

// --- Data-box filing ---

export type FilingKind =
	| 'vat-return'
	| 'control-statement'
	| 'vies-summary'
	| 'income-tax-return'
	| 'social-insurance';

export type FilingSubmissionStatus =
	| 'sending'
	| 'unknown'
	| 'sent'
	| 'delivered'
	| 'undeliverable'
	| 'failed';

/** What the user confirms before a send. The token is single use and expires. */
export interface FilingPreview {
	kind: FilingKind;
	documentId: number;
	environment: ISDSEnvironment;
	recipientBoxId: string;
	recipientName: string;
	fileName: string;
	annotation: string;
	sizeBytes: number;
	sha256: string;
	/** Passable and non-critical findings of the pre-send check. */
	findings: EPOFinding[];
	requiresAcceptWarnings: boolean;
	confirmToken: string;
	expiresAt: string;
}

export interface FilingSubmission {
	id: number;
	kind: FilingKind;
	documentId: number;
	channel: string;
	environment: ISDSEnvironment;
	recipientBoxId: string;
	recipientName: string;
	dmId: string;
	annotation: string;
	fileName: string;
	xmlSha256: string;
	status: FilingSubmissionStatus;
	dmMessageStatus: number | null;
	sentAt: string | null;
	deliveredAt: string | null;
	hasReceipt: boolean;
	createdAt: string;
}

export interface FilingRefreshResult {
	submission: FilingSubmission;
	/** True only when the document is filed: a delivered production submission. */
	documentFiled: boolean;
}

/** What the user found in the data box about a submission with an unknown outcome. */
export type FilingResolution = { action: 'attach'; dmId: string } | { action: 'notSent' };

export const filingApi = {
	preview(kind: FilingKind, id: number, environment: ISDSEnvironment) {
		return request<FilingPreview>(`/filings/${kind}/${id}/isds/preview`, {
			method: 'POST',
			body: JSON.stringify({ environment }),
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	send(
		kind: FilingKind,
		id: number,
		data: { environment: ISDSEnvironment; confirmToken: string; acceptWarnings: boolean }
	) {
		return request<FilingSubmission>(`/filings/${kind}/${id}/isds/send`, {
			method: 'POST',
			body: JSON.stringify(data),
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	submissions(kind: FilingKind, id: number) {
		return get<FilingSubmission[]>(`/filings/${kind}/${id}/isds/submissions`);
	},

	/** Asks ISDS for the delivery state. Runs only when the user clicks. */
	refresh(submissionId: number) {
		return request<FilingRefreshResult>(`/filings/submissions/${submissionId}/refresh`, {
			method: 'POST',
			body: JSON.stringify({}),
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	/** Settles a sending or unknown submission; ISDS is not contacted. */
	resolve(submissionId: number, resolution: FilingResolution) {
		return request<FilingSubmission>(`/filings/submissions/${submissionId}/resolve`, {
			method: 'POST',
			body: JSON.stringify(resolution),
			headers: ISDS_CONFIRM_HEADERS
		});
	},

	receiptUrl(submissionId: number): string {
		return `${API_BASE}/filings/submissions/${submissionId}/receipt.zfo`;
	}
};

// --- Codebooks (static EPO reference data) ---

export interface FinancialOffice {
	code: string;
	name: string;
}

export interface NACEEntry {
	code: string;
	name: string;
}

export const codebooksApi = {
	financialOffices() {
		return get<FinancialOffice[]>('/codebooks/financial-offices');
	},
	nace() {
		return get<NACEEntry[]>('/codebooks/nace');
	}
};

// --- Recurring Invoices API ---

export const recurringInvoicesApi = {
	list() {
		return get<RecurringInvoice[]>('/recurring-invoices');
	},

	getById(id: number) {
		return get<RecurringInvoice>(`/recurring-invoices/${id}`);
	},

	create(data: Partial<RecurringInvoice>) {
		return post<RecurringInvoice>('/recurring-invoices', data);
	},

	update(id: number, data: Partial<RecurringInvoice>) {
		return put<RecurringInvoice>(`/recurring-invoices/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/recurring-invoices/${id}`);
	},

	generate(id: number) {
		return post<Invoice>(`/recurring-invoices/${id}/generate`, {});
	},

	processDue() {
		return post<{ generated_count: number }>('/recurring-invoices/process-due', {});
	}
};

// --- Recurring Expenses API ---

export const recurringExpensesApi = {
	list(params?: { limit?: number; offset?: number }) {
		const query = new URLSearchParams();
		if (params?.limit) query.set('limit', String(params.limit));
		if (params?.offset) query.set('offset', String(params.offset));
		const qs = query.toString();
		return get<ListResponse<RecurringExpense>>(`/recurring-expenses${qs ? `?${qs}` : ''}`);
	},

	getById(id: number) {
		return get<RecurringExpense>(`/recurring-expenses/${id}`);
	},

	create(data: Partial<RecurringExpense>) {
		return post<RecurringExpense>('/recurring-expenses', data);
	},

	update(id: number, data: Partial<RecurringExpense>) {
		return put<RecurringExpense>(`/recurring-expenses/${id}`, data);
	},

	delete(id: number) {
		return del<void>(`/recurring-expenses/${id}`);
	},

	activate(id: number) {
		return post<void>(`/recurring-expenses/${id}/activate`, {});
	},

	deactivate(id: number) {
		return post<void>(`/recurring-expenses/${id}/deactivate`, {});
	},

	generate(asOfDate?: string) {
		return post<{ generated: number }>('/recurring-expenses/generate', {
			as_of_date: asOfDate || ''
		});
	}
};

// --- Import API ---

export interface ImportResponse {
	expense: Expense;
	document: ExpenseDocument;
	ocr?: OCRResult;
}

export const importApi = {
	async importDocument(file: File): Promise<ImportResponse> {
		const formData = new FormData();
		formData.append('file', file);
		const url = `${API_BASE}/expenses/import`;
		const response = await fetch(url, { method: 'POST', body: formData });
		if (!response.ok) {
			let body: unknown;
			try {
				body = await response.json();
			} catch {
				/* ignore */
			}
			throw new ApiError(response.status, response.statusText, body);
		}
		return response.json();
	}
};

// --- OCR API ---

export const ocrApi = {
	processDocument(documentId: number) {
		return post<OCRResult>(`/documents/${documentId}/ocr`, {});
	}
};

// --- Credit Note API (on invoices) ---

export interface CreditNoteRequest {
	items?: Array<{
		description: string;
		quantity: number;
		unit: string;
		unit_price: number;
		vat_rate_percent: number;
		sort_order: number;
	}>;
	reason: string;
}

// --- Exchange Rate API ---

export interface ExchangeRateResult {
	currency_code: string;
	rate: number;
	date: string;
}

export const exchangeRateApi = {
	getRate(currency: string, date?: string) {
		const query = new URLSearchParams({ currency });
		if (date) query.set('date', date);
		return get<ExchangeRateResult>(`/exchange-rate?${query.toString()}`);
	}
};

// --- Status History API ---

export interface InvoiceStatusChange {
	id: number;
	invoice_id: number;
	old_status: string;
	new_status: string;
	changed_at: string;
	note: string;
}

export const statusHistoryApi = {
	getHistory(invoiceId: number) {
		return get<InvoiceStatusChange[]>(`/invoices/${invoiceId}/history`);
	},

	checkOverdue() {
		return post<{ marked: number }>('/invoices/check-overdue', {});
	}
};

// --- Payment Reminder API ---

export interface PaymentReminder {
	id: number;
	invoice_id: number;
	reminder_number: number;
	sent_at: string;
	sent_to: string;
	subject: string;
	body_preview: string;
	created_at: string;
}

// RemindResult is the answer of POST /invoices/{id}/remind. A warning means the
// reminder went out but not everything about the send succeeded.
export interface RemindResult {
	reminder: PaymentReminder;
	warnings?: string[];
}

export const remindersApi = {
	sendReminder(invoiceId: number) {
		return post<RemindResult>(`/invoices/${invoiceId}/remind`, {});
	},

	listReminders(invoiceId: number) {
		return get<PaymentReminder[]>(`/invoices/${invoiceId}/reminders`);
	}
};

// --- VAT Return Types ---

export interface VATReturn {
	id: number;
	period: TaxPeriod;
	filing_type: string;
	output_vat_base_21: number;
	output_vat_amount_21: number;
	output_vat_base_12: number;
	output_vat_amount_12: number;
	output_vat_base_0: number;
	reverse_charge_base_21: number;
	reverse_charge_amount_21: number;
	reverse_charge_base_12: number;
	reverse_charge_amount_12: number;
	input_vat_base_21: number;
	input_vat_amount_21: number;
	input_vat_base_12: number;
	input_vat_amount_12: number;
	total_output_vat: number;
	total_input_vat: number;
	net_vat: number;
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

// --- VAT Control Statement Types ---

export interface ControlStatementLine {
	id: number;
	section: string;
	partner_dic: string;
	document_number: string;
	dppd: string;
	base: number;
	vat: number;
	vat_rate_percent: number;
	invoice_id: number | null;
	expense_id: number | null;
}

export interface ControlStatement {
	id: number;
	period: TaxPeriod;
	filing_type: string;
	lines: ControlStatementLine[] | null;
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

// --- VIES Summary Types ---

export interface VIESSummaryLine {
	id: number;
	partner_dic: string;
	country_code: string;
	total_amount: number;
	service_code: string;
}

export interface VIESSummary {
	id: number;
	period: TaxPeriod;
	filing_type: string;
	lines: VIESSummaryLine[] | null;
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

// --- VAT Returns API ---

export const vatReturnApi = {
	list(year?: number): Promise<VATReturn[]> {
		const query = year ? `?year=${year}` : '';
		return get<VATReturn[]>(`/vat-returns${query}`);
	},

	getById(id: number): Promise<VATReturn> {
		return get<VATReturn>(`/vat-returns/${id}`);
	},

	create(data: {
		year: number;
		month?: number;
		quarter?: number;
		filing_type?: string;
	}): Promise<VATReturn> {
		return post<VATReturn>('/vat-returns', data);
	},

	delete(id: number): Promise<void> {
		return del(`/vat-returns/${id}`);
	},

	recalculate(id: number): Promise<VATReturn> {
		return post<VATReturn>(`/vat-returns/${id}/recalculate`, {});
	},

	generateXml(id: number): Promise<VATReturn> {
		return post<VATReturn>(`/vat-returns/${id}/generate-xml`, {});
	},

	markFiled(id: number): Promise<VATReturn> {
		return post<VATReturn>(`/vat-returns/${id}/mark-filed`, {});
	}
};

// --- VAT Control Statements API ---

export const controlStatementApi = {
	list(year?: number) {
		const query = year ? `?year=${year}` : '';
		return get<ControlStatement[]>(`/vat-control-statements${query}`);
	},

	getById(id: number) {
		return get<ControlStatement>(`/vat-control-statements/${id}`);
	},

	create(data: { year: number; month: number; filing_type?: string }) {
		return post<ControlStatement>('/vat-control-statements', data);
	},

	delete(id: number) {
		return del<void>(`/vat-control-statements/${id}`);
	},

	recalculate(id: number) {
		return post<ControlStatement>(`/vat-control-statements/${id}/recalculate`);
	},

	generateXml(id: number) {
		return post<ControlStatement>(`/vat-control-statements/${id}/generate-xml`);
	},

	markFiled(id: number) {
		return post<ControlStatement>(`/vat-control-statements/${id}/mark-filed`);
	}
};

// --- VIES Summaries API ---

export const viesApi = {
	list(year?: number) {
		const query = year ? `?year=${year}` : '';
		return get<VIESSummary[]>(`/vies-summaries${query}`);
	},

	getById(id: number) {
		return get<VIESSummary>(`/vies-summaries/${id}`);
	},

	create(data: { year: number; quarter: number; filing_type?: string }) {
		return post<VIESSummary>('/vies-summaries', data);
	},

	delete(id: number) {
		return del<void>(`/vies-summaries/${id}`);
	},

	recalculate(id: number) {
		return post<VIESSummary>(`/vies-summaries/${id}/recalculate`);
	},

	generateXml(id: number) {
		return post<VIESSummary>(`/vies-summaries/${id}/generate-xml`);
	},

	markFiled(id: number) {
		return post<VIESSummary>(`/vies-summaries/${id}/mark-filed`);
	}
};

// --- Income Tax Return Types ---

export interface IncomeTaxReturn {
	id: number;
	year: number;
	filing_type: string;
	total_revenue: number;
	actual_expenses: number;
	flat_rate_percent: number;
	flat_rate_amount: number;
	used_expenses: number;
	tax_base: number;
	total_deductions: number;
	tax_base_rounded: number;
	tax_at_15: number;
	tax_at_23: number;
	total_tax: number;
	credit_basic: number;
	credit_spouse: number;
	credit_disability: number;
	credit_disability_12: number;
	credit_disability_3: number;
	credit_disability_ztpp: number;
	credit_student: number;
	total_credits: number;
	tax_after_credits: number;
	child_benefit: number;
	tax_after_benefit: number;
	prepayments: number;
	tax_due: number;
	capital_income_gross: number;
	capital_income_tax: number;
	capital_income_net: number;
	other_income_gross: number;
	other_income_expenses: number;
	other_income_exempt: number;
	other_income_net: number;
	// §6 employment income (DPC/DPP/HPP) aggregates
	section6_gross_income?: number;
	section6_income_without_advance?: number;
	section6_foreign_tax?: number;
	section6_tax_base?: number;
	section6_advance_withheld?: number;
	section6_withholding_credited?: number;
	section6_monthly_bonus_paid?: number;
	section6_certs_advance?: number;
	section6_certs_withholding?: number;
	section6_certs_bonus?: number;
	// Backend-emitted advisory warning codes (e.g. "progressive_rate_review").
	// Empty array or absent field = no warnings.
	warnings?: string[];
	tax_ruleset_id: string;
	tax_ruleset_status: string;
	tax_ruleset_hash: string;
	calculated_at?: string | null;
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

export interface AdvancePeriod {
	from_month: number;
	monthly_base: number;
	monthly_prepay: number;
}

export type SecondaryActivityReason =
	| ''
	| 'employment'
	| 'pension'
	| 'child_care'
	| 'maternity'
	| 'care'
	| 'student';

export interface SocialInsuranceOverview {
	id: number;
	year: number;
	filing_type: string;
	activity_months: number[];
	secondary_months: number[];
	secondary_reason: SecondaryActivityReason;
	/** Employment assessment base entered by the user, in halere; null = none. */
	employment_assessment_base: number | null;
	/** Employment base reported in row 29 of the overview, in halere; null = row empty. */
	reported_employment_base: number | null;
	main_tax_base_share: number;
	secondary_tax_base_share: number;
	secondary_assessment_base: number;
	main_partial_base: number;
	secondary_partial_base: number;
	secondary_decisive_amount: number;
	sum_base: number;
	insured_base: number;
	total_revenue: number;
	total_expenses: number;
	tax_base: number;
	assessment_base: number;
	min_assessment_base: number;
	final_assessment_base: number;
	insurance_rate: number;
	total_insurance: number;
	prepayments: number;
	difference: number;
	new_monthly_prepay: number;
	new_monthly_base: number | null;
	filing_method: FilingMethod;
	advance_year: number;
	advance_start_month: number;
	advance_periods: AdvancePeriod[];
	warnings: string[];
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

export type HealthNoMinimumReason = '' | 'employee' | 'state_insured' | 'ztp' | 'retirement_age';

export interface HealthInsuranceOverview {
	id: number;
	year: number;
	filing_type: string;
	activity_months: number[];
	total_revenue: number;
	total_expenses: number;
	tax_base: number;
	assessment_base: number;
	min_assessment_base: number;
	final_assessment_base: number;
	insurance_rate: number;
	total_insurance: number;
	prepayments: number;
	difference: number;
	new_monthly_prepay: number;
	no_minimum_months: number[];
	no_minimum_reason: HealthNoMinimumReason;
	filing_method: FilingMethod;
	advance_year: number;
	advance_start_month: number;
	warnings: string[];
	has_xml: boolean;
	status: string;
	filed_at: string | null;
	created_at: string;
	updated_at: string;
}

// --- Income Tax Returns API ---

export const incomeTaxApi = {
	list(year?: number) {
		const query = year ? `?year=${year}` : '';
		return get<IncomeTaxReturn[]>(`/income-tax-returns${query}`);
	},
	getById(id: number) {
		return get<IncomeTaxReturn>(`/income-tax-returns/${id}`);
	},
	create(data: { year: number; filing_type?: string }) {
		return post<IncomeTaxReturn>('/income-tax-returns', data);
	},
	delete(id: number) {
		return del<void>(`/income-tax-returns/${id}`);
	},
	recalculate(id: number) {
		return post<IncomeTaxReturn>(`/income-tax-returns/${id}/recalculate`, {});
	},
	generateXml(id: number) {
		return post<IncomeTaxReturn>(`/income-tax-returns/${id}/generate-xml`, {});
	},
	markFiled(id: number) {
		return post<IncomeTaxReturn>(`/income-tax-returns/${id}/mark-filed`, {});
	},
	xmlUrl(id: number): string {
		return `${API_BASE}/income-tax-returns/${id}/xml`;
	},
	bundleUrl(id: number): string {
		return `${API_BASE}/income-tax-returns/${id}/bundle`;
	}
};

// --- Social Insurance API ---

export const socialInsuranceApi = {
	list(year?: number) {
		const query = year ? `?year=${year}` : '';
		return get<SocialInsuranceOverview[]>(`/social-insurance${query}`);
	},
	getById(id: number) {
		return get<SocialInsuranceOverview>(`/social-insurance/${id}`);
	},
	create(data: { year: number; filing_type?: string; activity_months: number[] }) {
		return post<SocialInsuranceOverview>('/social-insurance', data);
	},
	delete(id: number) {
		return del<void>(`/social-insurance/${id}`);
	},
	recalculate(id: number) {
		return post<SocialInsuranceOverview>(`/social-insurance/${id}/recalculate`, {});
	},
	generateXml(id: number) {
		return post<SocialInsuranceOverview>(`/social-insurance/${id}/generate-xml`, {});
	},
	markFiled(id: number) {
		return post<SocialInsuranceOverview>(`/social-insurance/${id}/mark-filed`, {});
	},
	setActivityMonths(id: number, activityMonths: number[]) {
		return put<SocialInsuranceOverview>(`/social-insurance/${id}/activity-months`, {
			activity_months: activityMonths
		});
	},
	setSecondaryActivity(id: number, months: number[], reason: SecondaryActivityReason) {
		return put<SocialInsuranceOverview>(`/social-insurance/${id}/secondary-activity`, {
			months,
			reason
		});
	},
	setEmploymentBase(id: number, halere: number | null) {
		return put<SocialInsuranceOverview>(`/social-insurance/${id}/employment-base`, {
			employment_assessment_base: halere
		});
	}
};

// --- Health Insurance API ---

export const healthInsuranceApi = {
	list(year?: number) {
		const query = year ? `?year=${year}` : '';
		return get<HealthInsuranceOverview[]>(`/health-insurance${query}`);
	},
	getById(id: number) {
		return get<HealthInsuranceOverview>(`/health-insurance/${id}`);
	},
	create(data: { year: number; filing_type?: string; activity_months: number[] }) {
		return post<HealthInsuranceOverview>('/health-insurance', data);
	},
	delete(id: number) {
		return del<void>(`/health-insurance/${id}`);
	},
	recalculate(id: number) {
		return post<HealthInsuranceOverview>(`/health-insurance/${id}/recalculate`, {});
	},
	generateXml(id: number) {
		return post<HealthInsuranceOverview>(`/health-insurance/${id}/generate-xml`, {});
	},
	markFiled(id: number) {
		return post<HealthInsuranceOverview>(`/health-insurance/${id}/mark-filed`, {});
	},
	setActivityMonths(id: number, activityMonths: number[]) {
		return put<HealthInsuranceOverview>(`/health-insurance/${id}/activity-months`, {
			activity_months: activityMonths
		});
	},
	setNoMinimum(id: number, months: number[], reason: HealthNoMinimumReason) {
		return put<HealthInsuranceOverview>(`/health-insurance/${id}/no-minimum`, {
			months,
			reason
		});
	}
};

// --- Tax Constants Types ---

export interface TaxConstants {
	rule_set_id: string;
	rule_set_status: string;
	rule_set_hash: string;
	year: number;
	basic_credit: number;
	spouse_credit: number;
	spouse_income_limit: number;
	student_credit: number;
	disability_credit_1: number;
	disability_credit_3: number;
	disability_ztpp: number;
	child_benefit_1: number;
	child_benefit_2: number;
	child_benefit_3_plus: number;
	progressive_threshold: number;
	flat_rate_caps: Record<string, number>;
	deduction_cap_mortgage: number;
	deduction_cap_pension: number;
	deduction_cap_life_insurance: number;
	deduction_cap_savings_combined: number;
	deduction_cap_union: number;
	time_test_years: number;
	security_exemption_limit: number;
}

export const taxConstantsApi = {
	getByYear(year: number) {
		return get<TaxConstants>(`/tax-constants/${year}`);
	}
};

// --- Tax Year Settings Types ---

export type FilingMethod = '' | 'standard' | 'electronic' | 'advisor';

export interface TaxYearSettings {
	year: number;
	flat_rate_percent: number;
	filing_method: FilingMethod;
	prepayments: TaxPrepaymentMonth[];
}

export interface TaxPrepaymentMonth {
	month: number;
	tax_amount: number;
	social_amount: number;
	health_amount: number;
}

// --- Tax Year Settings API ---

export const taxYearSettingsApi = {
	getByYear(year: number) {
		return get<TaxYearSettings>(`/tax-year-settings/${year}`);
	},
	save(
		year: number,
		data: {
			flat_rate_percent: number;
			filing_method: FilingMethod;
			prepayments: TaxPrepaymentMonth[];
		}
	) {
		return put<void>(`/tax-year-settings/${year}`, data);
	}
};

// --- Tax Credits & Deductions Types ---

export interface TaxSpouseCredit {
	id: number;
	year: number;
	spouse_name: string;
	spouse_birth_number: string;
	spouse_income: number;
	spouse_ztp: boolean;
	months_claimed: number;
	child_under3_months: number;
	credit_amount: number;
	created_at: string;
	updated_at: string;
}

export interface TaxChildCredit {
	id: number;
	year: number;
	child_name: string;
	birth_number: string;
	child_order: number;
	months_claimed: number;
	ztp: boolean;
	credit_amount: number;
	created_at: string;
	updated_at: string;
}

export interface TaxPersonalCredits {
	year: number;
	is_student: boolean;
	student_months: number;
	disability_level: number;
	disability_months: number;
	ztpp: boolean;
	ztpp_months: number;
	credit_student: number;
	credit_disability: number;
	created_at: string;
	updated_at: string;
}

export interface TaxCreditsSummary {
	year: number;
	spouse: TaxSpouseCredit | null;
	children: TaxChildCredit[];
	personal: TaxPersonalCredits | null;
	total_credits: number;
	total_child_benefit: number;
}

export interface TaxDeduction {
	id: number;
	year: number;
	category: string;
	description: string;
	claimed_amount: number;
	max_amount: number;
	allowed_amount: number;
	documents?: TaxDeductionDocument[];
	created_at: string;
	updated_at: string;
}

export interface TaxDeductionDocument {
	id: number;
	tax_deduction_id: number;
	filename: string;
	content_type: string;
	size: number;
	extracted_amount: number;
	confidence: number;
	created_at: string;
}

export interface TaxExtractionResult {
	category: string;
	provider_name: string;
	provider_ico: string;
	contract_number: string;
	document_date: string;
	period_year: number;
	amount_czk: number;
	amount_halere: number;
	purpose: string;
	description_suggestion: string;
	confidence: number;
}

// --- Tax Credits API ---

export const taxCreditsApi = {
	getSummary(year: number) {
		return get<TaxCreditsSummary>(`/tax-credits/${year}`);
	},
	upsertSpouse(
		year: number,
		data: {
			spouse_name: string;
			spouse_birth_number: string;
			spouse_income: number;
			spouse_ztp: boolean;
			months_claimed: number;
			child_under3_months: number;
		}
	) {
		return put<TaxSpouseCredit>(`/tax-credits/${year}/spouse`, data);
	},
	deleteSpouse(year: number) {
		return del<void>(`/tax-credits/${year}/spouse`);
	},
	listChildren(year: number) {
		return get<TaxChildCredit[]>(`/tax-credits/${year}/children`);
	},
	createChild(
		year: number,
		data: {
			child_name: string;
			birth_number: string;
			child_order: number;
			months_claimed: number;
			ztp: boolean;
		}
	) {
		return post<TaxChildCredit>(`/tax-credits/${year}/children`, data);
	},
	updateChild(
		year: number,
		id: number,
		data: {
			child_name: string;
			birth_number: string;
			child_order: number;
			months_claimed: number;
			ztp: boolean;
		}
	) {
		return put<TaxChildCredit>(`/tax-credits/${year}/children/${id}`, data);
	},
	deleteChild(year: number, id: number) {
		return del<void>(`/tax-credits/${year}/children/${id}`);
	},
	upsertPersonal(
		year: number,
		data: {
			is_student: boolean;
			student_months: number;
			disability_level: number;
			disability_months: number;
			ztpp: boolean;
			ztpp_months: number;
		}
	) {
		return put<TaxPersonalCredits>(`/tax-credits/${year}/personal`, data);
	},
	copyFromYear(year: number, sourceYear: number) {
		return post<void>(`/tax-credits/${year}/copy-from/${sourceYear}`, {});
	}
};

// --- Tax Deductions API ---

export const taxDeductionsApi = {
	list(year: number) {
		return get<TaxDeduction[]>(`/tax-deductions/${year}`);
	},
	create(year: number, data: { category: string; description: string; claimed_amount: number }) {
		return post<TaxDeduction>(`/tax-deductions/${year}`, data);
	},
	update(
		year: number,
		id: number,
		data: { category: string; description: string; claimed_amount: number }
	) {
		return put<TaxDeduction>(`/tax-deductions/${year}/${id}`, data);
	},
	delete(year: number, id: number) {
		return del<void>(`/tax-deductions/${year}/${id}`);
	},
	listDocuments(year: number, deductionId: number) {
		return get<TaxDeductionDocument[]>(`/tax-deductions/${year}/${deductionId}/documents`);
	},
	async uploadDocument(
		year: number,
		deductionId: number,
		file: File
	): Promise<TaxDeductionDocument> {
		const formData = new FormData();
		formData.append('file', file);
		const response = await fetch(`${API_BASE}/tax-deductions/${year}/${deductionId}/documents`, {
			method: 'POST',
			body: formData
		});
		if (!response.ok) {
			let body: unknown;
			try {
				body = await response.json();
			} catch {
				/* ignore */
			}
			throw new ApiError(response.status, response.statusText, body);
		}
		return response.json();
	},
	deleteDocument(id: number) {
		return del<void>(`/tax-deduction-documents/${id}`);
	},
	downloadDocument(id: number): string {
		return `${API_BASE}/tax-deduction-documents/${id}/file`;
	},
	extractDocument(id: number) {
		return post<TaxExtractionResult>(`/tax-deduction-documents/${id}/extract`, {});
	}
};

// --- Investment Income Types ---

export interface InvestmentDocument {
	id: number;
	year: number;
	platform: string;
	kind: string; // "statement" (OCR-eligible) or "data" (raw export, attached only)
	filename: string;
	content_type: string;
	size: number;
	extraction_status: string;
	extraction_error?: string;
	created_at: string;
	updated_at: string;
}

export interface CapitalIncomeEntry {
	id: number;
	year: number;
	document_id?: number;
	category: string;
	description: string;
	income_date: string;
	gross_amount: number;
	withheld_tax_cz: number;
	withheld_tax_foreign: number;
	country_code: string;
	needs_declaring: boolean;
	net_amount: number;
	created_at: string;
	updated_at: string;
}

export interface SecurityTransaction {
	id: number;
	year: number;
	document_id?: number;
	asset_type: string;
	asset_name: string;
	isin: string;
	transaction_type: string;
	transaction_date: string;
	quantity: number;
	unit_price: number;
	total_amount: number;
	fees: number;
	currency_code: string;
	exchange_rate: number;
	cost_basis: number;
	computed_gain: number;
	time_test_exempt: boolean;
	exempt_amount: number;
	created_at: string;
	updated_at: string;
}

export interface InvestmentYearSummary {
	year: number;
	capital_income_gross: number;
	capital_income_tax: number;
	capital_income_net: number;
	other_income_gross: number;
	other_income_expenses: number;
	other_income_exempt: number;
	other_income_net: number;
}

export interface InvestmentExtractionResult {
	platform: string;
	capital_entries_count: number;
	transactions_count: number;
	confidence: number;
}

// --- Investment Income API ---

export const investmentsApi = {
	// Documents
	async uploadDocument(
		year: number,
		platform: string,
		file: File,
		kind: 'statement' | 'data' = 'statement'
	): Promise<InvestmentDocument> {
		const formData = new FormData();
		formData.append('file', file);
		formData.append('year', String(year));
		formData.append('platform', platform);
		formData.append('kind', kind);
		const response = await fetch(`${API_BASE}/investments/documents`, {
			method: 'POST',
			body: formData
		});
		if (!response.ok) {
			let body: unknown;
			try {
				body = await response.json();
			} catch {
				/* ignore */
			}
			throw new ApiError(response.status, response.statusText, body);
		}
		return response.json();
	},
	listDocuments(year: number) {
		return get<InvestmentDocument[]>(`/investments/documents?year=${year}`);
	},
	deleteDocument(id: number) {
		return del<void>(`/investments/documents/${id}`);
	},
	extractDocument(id: number) {
		return post<InvestmentExtractionResult>(`/investments/documents/${id}/extract`, {});
	},
	downloadDocumentUrl(id: number): string {
		return `${API_BASE}/investments/documents/${id}/download`;
	},

	// Capital income (§8)
	listCapitalIncome(year: number) {
		return get<CapitalIncomeEntry[]>(`/investments/capital-income?year=${year}`);
	},
	createCapitalIncome(data: {
		year: number;
		category: string;
		description: string;
		income_date: string;
		gross_amount: number;
		withheld_tax_cz: number;
		withheld_tax_foreign: number;
		country_code: string;
		needs_declaring: boolean;
	}) {
		return post<CapitalIncomeEntry>('/investments/capital-income', data);
	},
	updateCapitalIncome(
		id: number,
		data: {
			year: number;
			category: string;
			description: string;
			income_date: string;
			gross_amount: number;
			withheld_tax_cz: number;
			withheld_tax_foreign: number;
			country_code: string;
			needs_declaring: boolean;
		}
	) {
		return put<CapitalIncomeEntry>(`/investments/capital-income/${id}`, data);
	},
	deleteCapitalIncome(id: number) {
		return del<void>(`/investments/capital-income/${id}`);
	},

	// Security transactions (§10)
	listSecurityTransactions(year: number) {
		return get<SecurityTransaction[]>(`/investments/security-transactions?year=${year}`);
	},
	createSecurityTransaction(data: {
		year: number;
		asset_type: string;
		asset_name: string;
		isin: string;
		transaction_type: string;
		transaction_date: string;
		quantity: number;
		unit_price: number;
		total_amount: number;
		fees: number;
		currency_code: string;
		exchange_rate: number;
	}) {
		return post<SecurityTransaction>('/investments/security-transactions', data);
	},
	updateSecurityTransaction(
		id: number,
		data: {
			year: number;
			asset_type: string;
			asset_name: string;
			isin: string;
			transaction_type: string;
			transaction_date: string;
			quantity: number;
			unit_price: number;
			total_amount: number;
			fees: number;
			currency_code: string;
			exchange_rate: number;
		}
	) {
		return put<SecurityTransaction>(`/investments/security-transactions/${id}`, data);
	},
	deleteSecurityTransaction(id: number) {
		return del<void>(`/investments/security-transactions/${id}`);
	},

	// Computation
	getYearSummary(year: number) {
		return get<InvestmentYearSummary>(`/investments/summary/${year}`);
	},
	recalculateFifo(year: number) {
		return post<void>(`/investments/recalculate-fifo/${year}`, {});
	}
};

// --- Employment Income (§6) Types ---

export type EmploymentDocumentKind = 'advance' | 'withholding' | 'bonus';
export type CertificateType = 'advance' | 'withholding';
export type ContractType = 'dpc' | 'dpp' | 'hpp' | 'other';

export interface EmploymentDocument {
	id: number;
	year: number;
	kind: EmploymentDocumentKind;
	filename: string;
	content_type: string;
	size: number;
	extraction_status: 'pending' | 'extracted' | 'failed';
	extraction_error?: string;
	created_at: string;
}

export interface EmploymentCertificate {
	id: number;
	year: number;
	document_id?: number;
	certificate_type: CertificateType;
	employer_name: string;
	employer_ico: string;
	employer_address?: string;
	contract_type: ContractType;
	period_from: string; // YYYY-MM-DD
	period_to: string;
	gross_income_czk: number;
	income_without_advance_czk: number;
	foreign_tax_paid_czk: number;
	advance_tax_withheld_czk: number;
	annual_settlement_refund_czk: number;
	monthly_bonus_paid_czk: number;
	withheld_final_tax_czk: number;
	include_withholding_in_dap: boolean;
	notes?: string;
	confidence?: number;
	status: 'draft' | 'confirmed';
	created_at: string;
	updated_at: string;
}

// --- Employment Income (§6) API ---

export const employmentApi = {
	async uploadDocument(
		year: number,
		kind: EmploymentDocumentKind,
		file: File
	): Promise<EmploymentDocument> {
		const formData = new FormData();
		formData.append('file', file);
		const response = await fetch(`${API_BASE}/tax/employment/documents?year=${year}&kind=${kind}`, {
			method: 'POST',
			body: formData
		});
		if (!response.ok) {
			let body: unknown;
			try {
				body = await response.json();
			} catch {
				/* ignore */
			}
			throw new ApiError(response.status, response.statusText, body);
		}
		return response.json();
	},
	extractDocument(id: number) {
		return post<EmploymentCertificate>(`/tax/employment/documents/${id}/extract`, {});
	},
	listDocuments(year: number) {
		return get<EmploymentDocument[]>(`/tax/employment/documents?year=${year}`);
	},
	deleteDocument(id: number) {
		return del<void>(`/tax/employment/documents/${id}`);
	},

	listCertificates(year: number) {
		return get<EmploymentCertificate[]>(`/tax/employment/certificates?year=${year}`);
	},
	getCertificate(id: number) {
		return get<EmploymentCertificate>(`/tax/employment/certificates/${id}`);
	},
	createCertificate(cert: Partial<EmploymentCertificate>) {
		return post<EmploymentCertificate>('/tax/employment/certificates', cert);
	},
	updateCertificate(id: number, cert: Partial<EmploymentCertificate>) {
		return put<EmploymentCertificate>(`/tax/employment/certificates/${id}`, cert);
	},
	confirmCertificate(id: number) {
		return post<void>(`/tax/employment/certificates/${id}/confirm`, {});
	},
	deleteCertificate(id: number) {
		return del<void>(`/tax/employment/certificates/${id}`);
	}
};

// --- Fakturoid Import Types ---

export interface FakturoidImportResult {
	contacts_created: number;
	contacts_skipped: number;
	invoices_created: number;
	invoices_skipped: number;
	expenses_created: number;
	expenses_skipped: number;
	attachments_downloaded: number;
	attachments_skipped: number;
	errors: string[];
}

// --- Fakturoid Import API ---

export const fakturoidApi = {
	import(data: {
		slug: string;
		email: string;
		client_id: string;
		client_secret: string;
		download_attachments?: boolean;
	}) {
		return post<FakturoidImportResult>('/import/fakturoid/import', data);
	}
};

// --- Invoice Document Types ---

export interface InvoiceDocument {
	id: number;
	invoice_id: number;
	filename: string;
	content_type: string;
	size: number;
	created_at: string;
}

// --- Invoice Documents API ---

export const invoiceDocumentsApi = {
	listByInvoice(invoiceId: number) {
		return get<InvoiceDocument[]>(`/invoices/${invoiceId}/documents`);
	},

	getById(id: number) {
		return get<InvoiceDocument>(`/invoice-documents/${id}`);
	},

	getDownloadUrl(id: number): string {
		return `${API_BASE}/invoice-documents/${id}/download`;
	},

	delete(id: number) {
		return del<void>(`/invoice-documents/${id}`);
	}
};

// --- Dashboard Types ---

export interface MonthAmount {
	month: number;
	amount: number;
}

export interface RecentInvoice {
	id: number;
	invoice_number: string;
	customer_id: number;
	total_amount: number;
	status: string;
	issue_date: string;
}

export interface RecentExpense {
	id: number;
	description: string;
	category: string;
	amount: number;
	issue_date: string;
}

export interface DashboardData {
	revenue_current_month: number;
	expenses_current_month: number;
	unpaid_count: number;
	unpaid_total: number;
	overdue_count: number;
	overdue_total: number;
	monthly_revenue: MonthAmount[];
	monthly_expenses: MonthAmount[];
	recent_invoices: RecentInvoice[];
	recent_expenses: RecentExpense[];
}

// --- Dashboard API ---

export const dashboardApi = {
	get() {
		return get<DashboardData>('/dashboard');
	}
};

// --- Report Types ---

export interface MonthlyAmount {
	month: number;
	amount: number;
}

export interface QuarterlyAmount {
	quarter: number;
	amount: number;
}

export interface CategoryAmount {
	category: string;
	amount: number;
}

export interface RevenueReport {
	year: number;
	monthly: MonthlyAmount[];
	quarterly: QuarterlyAmount[];
	total: number;
}

export interface ExpenseReport {
	year: number;
	monthly: MonthlyAmount[];
	quarterly: QuarterlyAmount[];
	categories: CategoryAmount[];
}

export interface TopCustomer {
	customer_id: number;
	customer_name: string;
	total: number;
	invoice_count: number;
}

export interface ProfitLossReport {
	year: number;
	monthly_revenue: MonthlyAmount[];
	monthly_expenses: MonthlyAmount[];
}

export interface TaxDeadlineItem {
	name: string;
	date: string;
	type: string;
	description: string;
}

export interface TaxCalendar {
	year: number;
	deadlines: TaxDeadlineItem[];
}

// --- Reports API ---

export const reportsApi = {
	revenue(year: number) {
		return get<RevenueReport>(`/reports/revenue?year=${year}`);
	},
	expenses(year: number) {
		return get<ExpenseReport>(`/reports/expenses?year=${year}`);
	},
	topCustomers(year: number) {
		return get<TopCustomer[]>(`/reports/top-customers?year=${year}`);
	},
	profitLoss(year: number) {
		return get<ProfitLossReport>(`/reports/profit-loss?year=${year}`);
	},
	taxCalendar(year: number) {
		return get<TaxCalendar>(`/reports/tax-calendar?year=${year}`);
	}
};

// --- Audit Log API ---

export interface AuditLogEntry {
	id: number;
	entity_type: string;
	entity_id: number;
	action: string;
	old_values: string;
	new_values: string;
	created_at: string;
}

export interface AuditLogListResponse {
	items: AuditLogEntry[];
	total: number;
}

export const auditLogApi = {
	list(params?: {
		entity_type?: string;
		entity_id?: number;
		action?: string;
		from?: string;
		to?: string;
		limit?: number;
		offset?: number;
	}) {
		const query = new URLSearchParams();
		if (params?.entity_type) query.set('entity_type', params.entity_type);
		if (params?.entity_id != null) query.set('entity_id', String(params.entity_id));
		if (params?.action) query.set('action', params.action);
		if (params?.from) query.set('from', params.from);
		if (params?.to) query.set('to', params.to);
		if (params?.limit) query.set('limit', String(params.limit));
		if (params?.offset) query.set('offset', String(params.offset));
		const qs = query.toString();
		return get<AuditLogListResponse>(`/audit-log${qs ? `?${qs}` : ''}`);
	}
};

// --- Export API ---

export const exportApi = {
	invoicesUrl(year: number): string {
		return `${API_BASE}/export/invoices?year=${year}`;
	},
	expensesUrl(year: number): string {
		return `${API_BASE}/export/expenses?year=${year}`;
	}
};

// --- Backup API ---

export interface BackupRecord {
	id: number;
	filename: string;
	status: 'running' | 'completed' | 'failed';
	trigger: 'manual' | 'scheduled' | 'cli';
	destination: 'local' | 's3';
	size_bytes: number;
	file_count: number;
	db_migration_version: number;
	duration_ms: number;
	error_message?: string;
	created_at: string;
	completed_at?: string;
}

export interface BackupStatus {
	is_running: boolean;
	last_backup: BackupRecord | null;
	next_scheduled: string;
}

export const backupApi = {
	list() {
		return get<BackupRecord[]>('/backups');
	},
	getStatus() {
		return get<BackupStatus>('/backups/status');
	},
	create() {
		return post<BackupRecord>('/backups', {});
	},
	delete(id: number) {
		return del(`/backups/${id}`);
	},
	downloadUrl(id: number): string {
		return `${API_BASE}/backups/${id}/download`;
	}
};

// --- PDF Settings API ---

export interface PDFSettings {
	logo_path: string;
	accent_color: string;
	footer_text: string;
	show_qr: boolean;
	show_bank_details: boolean;
	font_size: 'small' | 'normal' | 'large';
	has_logo: boolean;
}

export const pdfSettingsApi = {
	get() {
		return get<PDFSettings>('/settings/pdf');
	},
	update(data: Omit<PDFSettings, 'logo_path' | 'has_logo'>) {
		return put<PDFSettings>('/settings/pdf', data);
	},
	async uploadLogo(file: File) {
		const form = new FormData();
		form.append('file', file);
		const resp = await fetch(`${API_BASE}/settings/logo`, { method: 'POST', body: form });
		if (!resp.ok) {
			const err = await resp.json().catch(() => ({ error: 'Upload failed' }));
			throw new Error(err.error || 'Upload failed');
		}
		return resp.json();
	},
	deleteLogo() {
		return del('/settings/logo');
	},
	logoUrl(): string {
		return `${API_BASE}/settings/logo`;
	},
	previewUrl(): string {
		return `${API_BASE}/settings/pdf-preview`;
	}
};

// --- EPO ("Otevřít v EPO") ---

export type EPOKind = 'vat-return' | 'control-statement' | 'vies-summary' | 'income-tax-return';

export interface EPOFinding {
	type: string;
	code: string;
	field: string;
	section: string;
	row: string;
	text: string;
}

export interface EPOOpenFormResult {
	url: string;
	warnings: EPOFinding[];
}

/** Returns the EPO findings carried by an error response (422), or an empty list. */
export function epoFindingsFromError(err: unknown): EPOFinding[] {
	if (!(err instanceof ApiError)) return [];
	const body = err.body;
	if (!body || typeof body !== 'object' || !('findings' in body)) return [];
	const findings = (body as { findings: unknown }).findings;
	return Array.isArray(findings) ? (findings as EPOFinding[]) : [];
}

export const epoApi = {
	openForm(kind: EPOKind, id: number): Promise<EPOOpenFormResult> {
		return post<EPOOpenFormResult>(`/epo/${kind}/${id}/open-form`);
	}
};
