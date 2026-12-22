(function () {
	'use strict';

	// --- Toast notifications ---
	function emitToast(message, type) {
		if (!message) return;
		window.dispatchEvent(new CustomEvent('mailaroo:toast', {
			detail: { message: String(message), type: type || 'info' }
		}));
	}

	window.mailarooToast = emitToast;

	// Handle HX-Trigger: {"showToast": "..."} (HTMX fires a DOM event named "showToast")
	document.addEventListener('showToast', function (evt) {
		const detail = evt.detail;
		const msg = (detail && typeof detail === 'object') ? (detail.value || detail.message) : detail;
		const type = (detail && typeof detail === 'object' && detail.type) ? detail.type : 'success';
		emitToast(msg, type);
	});

	// Surface HTMX 4xx/5xx and network errors instead of failing silently
	document.addEventListener('htmx:responseError', function (evt) {
		const xhr = evt.detail && evt.detail.xhr;
		if (!xhr) {
			emitToast('Request failed. Please try again.', 'error');
			return;
		}
		const status = xhr.status;
		let body = (xhr.responseText || '').trim();
		// Avoid dumping full HTML error pages into toasts
		if (body.startsWith('<') || body.length > 160) {
			body = '';
		}
		if (status === 403 && body.toLowerCase().includes('csrf')) {
			emitToast('Session token expired. Please refresh the page and try again.', 'error');
			return;
		}
		emitToast(body || ('Request failed (' + status + '). Please try again.'), 'error');
	});

	document.addEventListener('htmx:sendError', function () {
		emitToast('Network error. Please check your connection and try again.', 'error');
	});

	// --- CSRF header sync ---
	document.addEventListener('htmx:configRequest', function (evt) {
		const meta = document.querySelector('meta[name="csrf-token"]');
		if (meta && meta.content) {
			evt.detail.headers['X-CSRF-Token'] = meta.content;
		}
	});

	document.addEventListener('htmx:afterRequest', function (evt) {
		const xhr = evt.detail && evt.detail.xhr;
		if (!xhr) return;
		const newToken = xhr.getResponseHeader('X-CSRF-Token');
		if (newToken) {
			const meta = document.querySelector('meta[name="csrf-token"]');
			if (meta) meta.content = newToken;
		}
	});

	// --- Local timestamp formatting ---
	function formatLocalTimes() {
		document.querySelectorAll('[data-local-time]').forEach(function (el) {
			const raw = el.getAttribute('data-local-time');
			const date = new Date(raw);
			if (isNaN(date.getTime())) return;
			const format = el.getAttribute('data-format') || 'short';

			let options = { hour: 'numeric', minute: '2-digit', hour12: true };
			if (format === 'full') {
				options = {
					weekday: 'long',
					year: 'numeric',
					month: 'long',
					day: 'numeric',
					hour: 'numeric',
					minute: '2-digit',
					hour12: true
				};
			} else if (format === 'list') {
				options = {
					month: 'short',
					day: 'numeric',
					hour: 'numeric',
					minute: '2-digit',
					hour12: true
				};
			} else if (format === 'detail') {
				options = {
					month: 'short',
					day: 'numeric',
					hour: 'numeric',
					minute: '2-digit',
					second: '2-digit',
					hour12: true
				};
			}

			el.textContent = new Intl.DateTimeFormat('default', options).format(date);
			el.removeAttribute('data-local-time');
		});
	}

	// --- CodeMirror CSS editors ---
	function initCSSEditors() {
		if (typeof CodeMirror === 'undefined') return;
		document.querySelectorAll('textarea[data-css-editor]').forEach(function (ta) {
			if (ta.dataset.cmInitialized === 'true') return;
			if (ta.nextElementSibling && ta.nextElementSibling.classList.contains('CodeMirror')) {
				ta.dataset.cmInitialized = 'true';
				return;
			}
			ta.dataset.cmInitialized = 'true';
			const editor = CodeMirror.fromTextArea(ta, {
				mode: 'text/css',
				lineNumbers: true,
				extraKeys: {
					'Ctrl-S': function () {
						const form = ta.closest('form');
						if (form) form.querySelector('[type="submit"]')?.click();
					}
				}
			});
			const cm = editor.getWrapperElement();
			cm.style.height = '120px';
			editor.setSize(null, '120px');
			editor.on('change', function () {
				editor.save();
				ta.dispatchEvent(new Event('input', { bubbles: true }));
			});
		});
	}

	// --- Trix rich-text editor initialization (handles both pre- and post-upgrade) ---
	function initTrixEditors() {
		document.querySelectorAll('trix-editor[data-initial-html]').forEach(function (el) {
			if (el.dataset.trixBooted === 'true') return;
			el.dataset.trixBooted = 'true';

			const applyInitial = function () {
				if (!el.editor) return;
				const initialHTML = el.dataset.initialHtml;
				if (initialHTML) {
					el.editor.loadHTML(initialHTML);
				}
				if (el.dataset.autofocusBody === 'true') {
					el.focus();
				}
			};

			if (el.editor) {
				applyInitial();
			} else {
				el.addEventListener('trix-initialize', applyInitial, { once: true });
			}
		});
	}

	// --- Sandboxed email iframe auto-resizing ---
	function resizeEmailIframe(iframe) {
		try {
			const doc = iframe.contentDocument;
			if (!doc || !doc.body) return;
			const height = Math.max(
				doc.body.scrollHeight || 0,
				doc.documentElement ? doc.documentElement.offsetHeight : 0,
				200
			);
			const targetHeight = (height + 24) + 'px';
			if (iframe.style.height !== targetHeight) {
				iframe.style.height = targetHeight;
			}
		} catch (_) {
			// Cross-origin fallback: keep min-height
		}
	}

	function initEmailIframes() {
		document.querySelectorAll('iframe[data-email-frame]').forEach(function (iframe) {
			if (iframe.dataset.frameBound === 'true') return;
			iframe.dataset.frameBound = 'true';

			let activeObserver = null;

			const onLoad = function () {
				resizeEmailIframe(iframe);
				try {
					const doc = iframe.contentDocument;
					if (!doc || !doc.body) return;
					if (activeObserver) {
						activeObserver.disconnect();
						activeObserver = null;
					}
					if (typeof ResizeObserver !== 'undefined') {
						// Observe doc.body from the parent window's execution context.
						// Do not attach addEventListener to nodes inside the sandboxed
						// srcdoc frame (which intentionally omits allow-scripts), as
						// Chromium/WebKit block invoking listeners whose target lives
						// in a script-sandboxed document.
						activeObserver = new ResizeObserver(function () {
							if (!iframe.isConnected) {
								activeObserver.disconnect();
								return;
							}
							resizeEmailIframe(iframe);
						});
						activeObserver.observe(doc.body);
					}
				} catch (_) {
					// Ignore
				}
			};

			iframe.addEventListener('load', onLoad);
			if (
				iframe.contentDocument &&
				iframe.contentDocument.readyState === 'complete' &&
				iframe.contentDocument.URL !== 'about:blank'
			) {
				onLoad();
			}
		});
	}

	// --- Preserve sidebar scroll position across OOB swaps ---
	let savedSidebarScroll = 0;
	document.addEventListener('htmx:beforeSwap', function () {
		const nav = document.getElementById('sidebar-nav');
		if (nav) savedSidebarScroll = nav.scrollTop;
	});
	document.addEventListener('htmx:afterSettle', function () {
		const nav = document.getElementById('sidebar-nav');
		if (nav && savedSidebarScroll > 0) {
			nav.scrollTop = savedSidebarScroll;
		}
	});

	// --- Scoped SSE handling for new-mail ---
	document.addEventListener('htmx:sseMessage', function (evt) {
		if (!evt.detail || evt.detail.type !== 'new-mail') return;
		let payload = null;
		try {
			payload = JSON.parse(evt.detail.data);
		} catch (_) {
			return;
		}
		if (!payload || !payload.mailbox_id) return;
		const mailboxID = payload.mailbox_id;

		// 1. Update ONLY the affected mailbox's unread badge
		const badge = document.getElementById('badge-' + mailboxID + '-mail');
		if (badge) {
			htmx.ajax('GET', '/mailbox/' + mailboxID + '/unread-count', {
				target: badge,
				swap: 'innerHTML'
			});
		}

		// 2. If the user is viewing this mailbox's main inbox list, either refresh
		//    the list quietly (when idle) or show a non-intrusive refresh banner.
		const view = document.getElementById('mailbox-view');
		if (!view) return;
		if (view.dataset.mailboxId !== mailboxID) return;
		if (view.dataset.filter !== 'mail') return;

		const scroller = document.getElementById('email-list-scroller');
		const isScrolled = scroller && scroller.scrollTop > 40;
		const hasSelection = view.querySelector('input[data-email-select]:checked') !== null;
		const active = document.activeElement;
		const isTyping = active && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA');

		if (isScrolled || hasSelection || isTyping) {
			window.dispatchEvent(new CustomEvent('mailaroo:new-mail-available', {
				detail: { mailboxID: mailboxID }
			}));
			return;
		}

		const listContainer = document.getElementById('email-list-container');
		if (listContainer) {
			htmx.ajax('GET', window.location.pathname + window.location.search, {
				target: '#email-list-container',
				select: '#email-list-container',
				swap: 'outerHTML'
			});
		}
	});

	// Handle explicit unread count refresh triggers (e.g. Refresh button)
	document.addEventListener('updateUnreadCount', function (evt) {
		const detail = evt.detail || {};
		let mailboxID = detail.mailboxID;
		if (!mailboxID) {
			const view = document.getElementById('mailbox-view');
			if (view) mailboxID = view.dataset.mailboxId;
		}
		if (!mailboxID) return;
		const badge = document.getElementById('badge-' + mailboxID + '-mail');
		if (badge) {
			htmx.ajax('GET', '/mailbox/' + mailboxID + '/unread-count', {
				target: badge,
				swap: 'innerHTML'
			});
		}
	});

	function bootAll() {
		formatLocalTimes();
		initCSSEditors();
		initTrixEditors();
		initEmailIframes();
	}

	document.addEventListener('DOMContentLoaded', bootAll);
	document.addEventListener('htmx:afterSettle', bootAll);
})();
