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

	// --- Mail refresh helpers & return-to-window check ---
	function isMailboxUserBusy(view) {
		const scroller = document.getElementById('email-list-scroller');
		const isScrolled = scroller && scroller.scrollTop > 40;
		const hasSelection = view.querySelector('input[data-email-select]:checked') !== null;
		const active = document.activeElement;
		const isTyping = active && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA');
		return Boolean(isScrolled || hasSelection || isTyping);
	}

	function refreshMailboxList(mailboxID) {
		const listContainer = document.getElementById('email-list-container');
		if (!listContainer) return;
		htmx.ajax('GET', window.location.pathname + window.location.search, {
			target: '#email-list-container',
			select: '#email-list-container',
			swap: 'outerHTML'
		});
		if (mailboxID) {
			window.dispatchEvent(new CustomEvent('mailaroo:mail-refreshed', {
				detail: { mailboxID: mailboxID }
			}));
		}
	}

	function refreshUnreadBadge(mailboxID) {
		const badge = document.getElementById('badge-' + mailboxID + '-mail');
		if (!badge) return;
		htmx.ajax('GET', '/mailbox/' + mailboxID + '/unread-count', {
			target: badge,
			swap: 'innerHTML'
		});
	}

	let lastReturnCheck = Date.now();
	function checkMailOnReturn() {
		if (document.visibilityState === 'hidden') return;
		const now = Date.now();
		if (now - lastReturnCheck < 2000) return;

		const view = document.getElementById('mailbox-view');
		if (!view) return;
		const filter = view.dataset.filter;
		if (!filter || filter === 'search' || filter === 'all') return;

		lastReturnCheck = now;
		if (isMailboxUserBusy(view)) {
			refreshUnreadBadge(view.dataset.mailboxId);
			return;
		}
		refreshMailboxList(view.dataset.mailboxId);
	}

	document.addEventListener('visibilitychange', function () {
		if (document.visibilityState === 'visible') checkMailOnReturn();
	});
	window.addEventListener('focus', checkMailOnReturn);
	document.addEventListener('htmx:afterSettle', function (evt) {
		const target = evt.detail && evt.detail.target;
		if (target && (target.id === 'main-content' || target.id === 'email-list-container')) {
			lastReturnCheck = Date.now();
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
		refreshUnreadBadge(mailboxID);

		// 2. If the user is viewing this mailbox's main inbox list, either refresh
		//    the list quietly (when idle) or show a non-intrusive refresh banner.
		const view = document.getElementById('mailbox-view');
		if (!view) return;
		if (view.dataset.mailboxId !== mailboxID) return;
		if (view.dataset.filter !== 'mail') return;

		if (isMailboxUserBusy(view)) {
			window.dispatchEvent(new CustomEvent('mailaroo:new-mail-available', {
				detail: { mailboxID: mailboxID }
			}));
			return;
		}

		refreshMailboxList(mailboxID);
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
		refreshUnreadBadge(mailboxID);
	});

	// --- Compose Alpine component (Plain Text / Rich Text / Markdown) ---
	window.mailarooCompose = function (cfg) {
		const validModes = ['plain', 'html', 'markdown'];
		let initialMode = cfg.initialMode;
		if (!validModes.includes(initialMode)) {
			try {
				const saved = localStorage.getItem('mailaroo_compose_mode');
				initialMode = validModes.includes(saved) ? saved : 'html';
			} catch (_) {
				initialMode = 'html';
			}
		}

		function csrfToken() {
			const meta = document.querySelector('meta[name="csrf-token"]');
			return meta ? meta.content : '';
		}

		async function renderMarkdownPreview(md) {
			const body = new URLSearchParams();
			body.set('markdown', md || '');
			const resp = await fetch('/compose/markdown-preview', {
				method: 'POST',
				headers: {
					'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
					'X-CSRF-Token': csrfToken()
				},
				body: body.toString()
			});
			if (!resp.ok) {
				throw new Error('Preview request failed');
			}
			return await resp.text();
		}

		return {
			sending: false,
			dragging: false,
			mdDragging: false,
			draftTimer: null,
			attachments: [],
			inlineImages: [],
			inlineImageSeq: 0,
			mode: initialMode,
			mdTab: 'write',
			mdPreviewHTML: '',
			mdPreviewLoading: false,
			showCc: !!cfg.showCc,
			showBcc: !!cfg.showBcc,
			focusField: cfg.focusField || 'to',

			init() {
				this.$nextTick(() => {
					if (this.focusField === 'to') {
						document.getElementById('to')?.focus();
					} else if (this.focusField === 'subject') {
						document.getElementById('subject')?.focus();
					} else if (this.mode === 'plain') {
						document.getElementById('body')?.focus();
					} else if (this.mode === 'markdown') {
						document.getElementById('body_markdown')?.focus();
					}
				});
			},

			async setMode(nextMode) {
				if (this.mode === nextMode || !validModes.includes(nextMode)) return;
				const prevMode = this.mode;
				const plainEl = document.getElementById('body');
				const mdEl = document.getElementById('body_markdown');
				const trix = document.querySelector('trix-editor');

				let currentText = '';
				if (prevMode === 'plain' && plainEl) {
					currentText = plainEl.value;
				} else if (prevMode === 'markdown' && mdEl) {
					currentText = mdEl.value;
				} else if (prevMode === 'html' && trix?.editor) {
					currentText = (trix.editor.getDocument()?.toString() || '').replace(/\n$/, '');
				}

				if (nextMode === 'plain' && plainEl) {
					if (currentText.trim() !== '') plainEl.value = currentText;
				} else if (nextMode === 'markdown' && mdEl) {
					if (currentText.trim() !== '') mdEl.value = currentText;
					this.mdTab = 'write';
				} else if (nextMode === 'html' && trix?.editor) {
					if (currentText.trim() !== '') {
						if (prevMode === 'markdown') {
							try {
								const html = await renderMarkdownPreview(currentText);
								trix.editor.loadHTML(html);
							} catch (_) {
								const escaped = currentText.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\n/g, '<br>');
								trix.editor.loadHTML(escaped);
							}
						} else {
							const escaped = currentText.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\n/g, '<br>');
							trix.editor.loadHTML(escaped);
						}
					}
				}

				this.mode = nextMode;
				try {
					localStorage.setItem('mailaroo_compose_mode', nextMode);
				} catch (_) {}

				this.$nextTick(() => {
					if (nextMode === 'plain') plainEl?.focus();
					else if (nextMode === 'markdown') mdEl?.focus();
					else if (nextMode === 'html') trix?.focus();
				});
			},

			async showMarkdownPreview() {
				this.mdTab = 'preview';
				const mdEl = document.getElementById('body_markdown');
				const md = mdEl ? mdEl.value : '';
				this.mdPreviewLoading = true;
				try {
					let html = await renderMarkdownPreview(md);
					this.inlineImages.forEach(img => {
						html = html.split('src="cid:' + img.cid + '"').join('src="' + img.url + '"');
					});
					this.mdPreviewHTML = html;
				} catch (_) {
					this.mdPreviewHTML = '<p class="text-sm text-red-500">Could not render preview. Please try again.</p>';
				} finally {
					this.mdPreviewLoading = false;
				}
			},

			addInlineImages(fileList) {
				const allowed = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp']);
				const ta = document.getElementById('body_markdown');
				const snippets = [];
				let rejected = 0;

				Array.from(fileList || []).forEach(file => {
					if (!allowed.has(file.type)) {
						rejected++;
						return;
					}
					this.inlineImageSeq++;
					const cid = 'img-' + this.inlineImageSeq;
					let name = file.name || ('image-' + this.inlineImageSeq + '.' + (file.type.split('/')[1] || 'png'));
					let uploadFile = file;
					if (!file.name) {
						try {
							uploadFile = new File([file], name, { type: file.type });
						} catch (_) {}
					}
					const alt = name.replace(/\.[^.]+$/, '').replace(/[\[\]]/g, '').trim() || 'image';
					const url = URL.createObjectURL(uploadFile);
					this.inlineImages.push({ cid, file: uploadFile, name, url });
					snippets.push('![' + alt + '](cid:' + cid + ')');
				});

				if (rejected > 0) {
					emitToast('Only PNG, JPEG, GIF, and WebP images can be embedded inline.', 'error');
				}
				if (snippets.length === 0) return;

				this.syncInlineImages();
				this.mdTab = 'write';

				if (ta) {
					const start = ta.selectionStart ?? ta.value.length;
					const end = ta.selectionEnd ?? ta.value.length;
					const needsLeading = start > 0 && ta.value[start - 1] !== '\n';
					const text = (needsLeading ? '\n' : '') + snippets.join('\n') + '\n';
					ta.setRangeText(text, start, end, 'end');
					ta.focus();
					ta.dispatchEvent(new Event('input', { bubbles: true }));
				}
			},

			removeInlineImage(cid) {
				const idx = this.inlineImages.findIndex(i => i.cid === cid);
				if (idx === -1) return;
				const [removed] = this.inlineImages.splice(idx, 1);
				if (removed && removed.url) {
					URL.revokeObjectURL(removed.url);
				}
				this.syncInlineImages();
				const ta = document.getElementById('body_markdown');
				if (ta) {
					const escapedCid = cid.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
					const re = new RegExp('!\\[[^\\]]*\\]\\(cid:' + escapedCid + '\\)\\n?', 'g');
					const next = ta.value.replace(re, '');
					if (next !== ta.value) {
						ta.value = next;
						ta.dispatchEvent(new Event('input', { bubbles: true }));
					}
				}
				if (this.mdTab === 'preview') {
					this.showMarkdownPreview();
				}
			},

			syncInlineImages() {
				if (!this.$refs.inlineImageInput) return;
				const dt = new DataTransfer();
				this.inlineImages.forEach(img => dt.items.add(img.file));
				this.$refs.inlineImageInput.files = dt.files;
			},

			mdPaste(evt) {
				const items = evt.clipboardData && evt.clipboardData.items;
				if (!items) return;
				const imageFiles = [];
				for (let i = 0; i < items.length; i++) {
					if (items[i].kind === 'file' && items[i].type.startsWith('image/')) {
						const f = items[i].getAsFile();
						if (f) imageFiles.push(f);
					}
				}
				if (imageFiles.length > 0) {
					evt.preventDefault();
					this.addInlineImages(imageFiles);
				}
			},

			mdDrop(evt) {
				this.mdDragging = false;
				const files = evt.dataTransfer && evt.dataTransfer.files;
				if (!files || files.length === 0) return;
				this.addInlineImages(files);
			},

			mdWrap(before, after, placeholder) {
				const ta = document.getElementById('body_markdown');
				if (!ta) return;
				this.mdTab = 'write';
				const start = ta.selectionStart ?? ta.value.length;
				const end = ta.selectionEnd ?? ta.value.length;
				const selected = ta.value.slice(start, end) || placeholder;
				const replacement = before + selected + after;
				ta.setRangeText(replacement, start, end, 'select');
				ta.selectionStart = start + before.length;
				ta.selectionEnd = start + before.length + selected.length;
				ta.focus();
				ta.dispatchEvent(new Event('input', { bubbles: true }));
			},

			mdPrefixLine(prefix, placeholder) {
				const ta = document.getElementById('body_markdown');
				if (!ta) return;
				this.mdTab = 'write';
				const start = ta.selectionStart ?? ta.value.length;
				const end = ta.selectionEnd ?? ta.value.length;
				const selected = ta.value.slice(start, end);
				if (selected) {
					const lines = selected.split('\n').map(l => prefix + l).join('\n');
					ta.setRangeText(lines, start, end, 'end');
				} else {
					const needsNewline = start > 0 && ta.value[start - 1] !== '\n';
					const ins = (needsNewline ? '\n' : '') + prefix + placeholder;
					ta.setRangeText(ins, start, end, 'select');
					const textStart = start + (needsNewline ? 1 : 0) + prefix.length;
					ta.selectionStart = textStart;
					ta.selectionEnd = textStart + placeholder.length;
				}
				ta.focus();
				ta.dispatchEvent(new Event('input', { bubbles: true }));
			},

			mdInsertLink() {
				const ta = document.getElementById('body_markdown');
				if (!ta) return;
				this.mdTab = 'write';
				const start = ta.selectionStart ?? ta.value.length;
				const end = ta.selectionEnd ?? ta.value.length;
				const selected = ta.value.slice(start, end) || 'link text';
				const urlPlaceholder = 'https://';
				const replacement = '[' + selected + '](' + urlPlaceholder + ')';
				ta.setRangeText(replacement, start, end, 'select');
				const urlStart = start + selected.length + 3;
				ta.selectionStart = urlStart;
				ta.selectionEnd = urlStart + urlPlaceholder.length;
				ta.focus();
				ta.dispatchEvent(new Event('input', { bubbles: true }));
			},

			mdInsertDivider() {
				const ta = document.getElementById('body_markdown');
				if (!ta) return;
				this.mdTab = 'write';
				const start = ta.selectionStart ?? ta.value.length;
				const end = ta.selectionEnd ?? ta.value.length;
				const prefix = start === 0 ? '' : (ta.value[start - 1] === '\n' ? '\n' : '\n\n');
				const insertion = prefix + '---\n\n';
				ta.setRangeText(insertion, start, end, 'end');
				ta.focus();
				ta.dispatchEvent(new Event('input', { bubbles: true }));
			},

			mdKeydown(evt) {
				if (evt.metaKey || evt.ctrlKey) {
					const k = evt.key.toLowerCase();
					if (k === 'b') {
						evt.preventDefault();
						this.mdWrap('**', '**', 'bold text');
					} else if (k === 'i') {
						evt.preventDefault();
						this.mdWrap('*', '*', 'italic text');
					} else if (k === 'k') {
						evt.preventDefault();
						this.mdInsertLink();
					}
					return;
				}

				if (evt.key === 'Enter' && !evt.shiftKey && !evt.altKey) {
					const ta = evt.target;
					if (!ta || typeof ta.selectionStart !== 'number') return;
					const start = ta.selectionStart;
					const end = ta.selectionEnd;
					const lineStart = ta.value.lastIndexOf('\n', start - 1) + 1;
					const lineEndIdx = ta.value.indexOf('\n', end);
					const lineEnd = lineEndIdx === -1 ? ta.value.length : lineEndIdx;
					const beforeCursor = ta.value.slice(lineStart, start);
					const afterCursor = ta.value.slice(end, lineEnd);

					// Continue blockquotes on Enter (pressing Enter on an empty quote line exits the quote)
					const quoteMatch = beforeCursor.match(/^(\s*(?:>\s*)+)(.*)$/);
					if (quoteMatch) {
						evt.preventDefault();
						const rawPrefix = quoteMatch[1];
						const contentBefore = quoteMatch[2];
						if (contentBefore.trim() === '' && afterCursor.trim() === '') {
							ta.setRangeText('', lineStart, lineEnd, 'end');
						} else {
							const nextPrefix = rawPrefix.endsWith(' ') ? rawPrefix : rawPrefix + ' ';
							ta.setRangeText('\n' + nextPrefix, start, end, 'end');
						}
						ta.dispatchEvent(new Event('input', { bubbles: true }));
						return;
					}

					// Continue checklists (- [ ] / - [x]) on Enter
					const taskMatch = beforeCursor.match(/^(\s*[-*+]\s+)\[[ xX]\]\s+(.*)$/);
					if (taskMatch) {
						evt.preventDefault();
						if (taskMatch[2].trim() === '' && afterCursor.trim() === '') {
							ta.setRangeText('', lineStart, lineEnd, 'end');
						} else {
							ta.setRangeText('\n' + taskMatch[1] + '[ ] ', start, end, 'end');
						}
						ta.dispatchEvent(new Event('input', { bubbles: true }));
						return;
					}

					// Continue bulleted lists on Enter
					const bulletMatch = beforeCursor.match(/^(\s*[-*+]\s+)(.*)$/);
					if (bulletMatch) {
						evt.preventDefault();
						if (bulletMatch[2].trim() === '' && afterCursor.trim() === '') {
							ta.setRangeText('', lineStart, lineEnd, 'end');
						} else {
							ta.setRangeText('\n' + bulletMatch[1], start, end, 'end');
						}
						ta.dispatchEvent(new Event('input', { bubbles: true }));
						return;
					}

					// Continue numbered lists on Enter
					const numMatch = beforeCursor.match(/^(\s*)(\d+)\.(\s+)(.*)$/);
					if (numMatch) {
						evt.preventDefault();
						if (numMatch[4].trim() === '' && afterCursor.trim() === '') {
							ta.setRangeText('', lineStart, lineEnd, 'end');
						} else {
							const nextNum = parseInt(numMatch[2], 10) + 1;
							ta.setRangeText('\n' + numMatch[1] + nextNum + '.' + numMatch[3], start, end, 'end');
						}
						ta.dispatchEvent(new Event('input', { bubbles: true }));
						return;
					}
				}
			},

			scheduleDraftSave() {
				if (this.sending) return;
				clearTimeout(this.draftTimer);
				this.draftTimer = setTimeout(() => {
					if (this.sending) return;
					const form = document.getElementById('compose-form');
					if (!form) return;
					htmx.ajax('POST', '/draft', { source: form, target: '#draft-status', swap: 'innerHTML' });
				}, 2000);
			},

			cancelDraftSave() {
				clearTimeout(this.draftTimer);
				this.draftTimer = null;
			},

			handleFiles(files) {
				Array.from(files).forEach(file => {
					if (!this.attachments.find(a => a.name === file.name && a.size === file.size)) {
						this.attachments.push(file);
					}
				});
				this.syncFiles();
			},

			removeFile(index) {
				this.attachments.splice(index, 1);
				this.syncFiles();
			},

			syncFiles() {
				const dt = new DataTransfer();
				this.attachments.forEach(file => dt.items.add(file));
				this.$refs.fileInput.files = dt.files;
			}
		};
	};

	// --- CSP-safe click propagation guard (replaces inline onclick="event.stopPropagation()") ---
	function initStopPropagation() {
		document.querySelectorAll('[data-stop-propagation]').forEach(function (el) {
			if (el.dataset.stopPropBound === 'true') return;
			el.dataset.stopPropBound = 'true';
			el.addEventListener('click', function (evt) {
				evt.stopPropagation();
			});
		});
	}

	function bootAll() {
		initStopPropagation();
		formatLocalTimes();
		initCSSEditors();
		initTrixEditors();
		initEmailIframes();
	}

	document.addEventListener('DOMContentLoaded', bootAll);
	document.addEventListener('htmx:afterSwap', initStopPropagation);
	document.addEventListener('htmx:afterSettle', bootAll);
})();
