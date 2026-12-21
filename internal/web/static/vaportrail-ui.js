/**
 * VaporTrail Shared UI Toolkit
 * Bootstrap 5.3 compatible UI helpers, request race guards, chart loading overlays,
 * accessible notifications/modals, clipboard helper, and standardized time-range toolbar.
 */
(function (globalScope) {
    'use strict';

    // ============================================
    // CONSTANTS & INTERNAL HELPERS
    // ============================================

    const PRESET_DURATIONS_MS = Object.freeze({
        '15m': 15 * 60 * 1000,
        '1h': 60 * 60 * 1000,
        '6h': 6 * 60 * 60 * 1000,
        '24h': 24 * 60 * 60 * 1000,
        '7d': 7 * 24 * 60 * 60 * 1000,
        '30d': 30 * 24 * 60 * 60 * 1000
    });

    const VALID_VARIANTS = Object.freeze([
        'primary',
        'secondary',
        'success',
        'danger',
        'warning',
        'info'
    ]);

    const DARK_BG_VARIANTS = new Set(['primary', 'secondary', 'success', 'danger']);

    const AUTO_REFRESH_OPTIONS = Object.freeze([
        { value: 0, label: 'Off' },
        { value: 10, label: '10s' },
        { value: 30, label: '30s' },
        { value: 60, label: '60s' }
    ]);

    let toolbarCounter = 0;
    const copyBtnTimers = new WeakMap();

    function normalizeVariant(variant, fallback) {
        const candidate = String(variant || '').trim().toLowerCase();
        return VALID_VARIANTS.includes(candidate) ? candidate : fallback;
    }

    function resolveElement(target) {
        if (!target) return null;
        if (typeof target === 'string') {
            return typeof document !== 'undefined' ? document.querySelector(target) : null;
        }
        return target;
    }

    function pad2(n) {
        return String(n).padStart(2, '0');
    }

    function parseDateInput(value) {
        if (value instanceof Date) {
            return Number.isNaN(value.getTime()) ? null : new Date(value.getTime());
        }
        if (typeof value === 'number') {
            const d = new Date(value);
            return Number.isNaN(d.getTime()) ? null : d;
        }
        if (typeof value === 'string' && value.trim() !== '') {
            const d = new Date(value);
            return Number.isNaN(d.getTime()) ? null : d;
        }
        return null;
    }

    function queryById(root, id) {
        if (!root) return null;
        if (typeof CSS !== 'undefined' && typeof CSS.escape === 'function') {
            return root.querySelector(`#${CSS.escape(id)}`);
        }
        const escaped = String(id).replace(/\\/g, '\\\\').replace(/"/g, '\\"');
        return root.querySelector(`[id="${escaped}"]`);
    }

    function getBootstrap() {
        return typeof window !== 'undefined' && window.bootstrap ? window.bootstrap : null;
    }

    // ============================================
    // FORMATTING & ESCAPING UTILITIES
    // ============================================

    /**
     * Escape HTML special characters to prevent XSS.
     */
    function escapeHTML(str) {
        return String(str ?? '')
            .replace(/&/g, '&amp;')
            .replace(/</g, '&lt;')
            .replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;')
            .replace(/'/g, '&#39;');
    }

    /**
     * Convert a Date to local ISO string (YYYY-MM-DDTHH:mm:ss) for datetime-local inputs.
     */
    function toLocalISO(date) {
        const d = parseDateInput(date);
        if (!d) return '';
        const year = String(d.getFullYear()).padStart(4, '0');
        const month = pad2(d.getMonth() + 1);
        const day = pad2(d.getDate());
        const hours = pad2(d.getHours());
        const minutes = pad2(d.getMinutes());
        const seconds = pad2(d.getSeconds());
        return `${year}-${month}-${day}T${hours}:${minutes}:${seconds}`;
    }

    /**
     * Convert a preset string ('15m', '1h', '6h', '24h', '7d', '30d', or '<N><s|m|h|d>') to milliseconds.
     * Returns null if invalid.
     */
    function formatPresetDurationMs(preset) {
        const key = String(preset || '').trim().toLowerCase();
        if (Object.prototype.hasOwnProperty.call(PRESET_DURATIONS_MS, key)) {
            return PRESET_DURATIONS_MS[key];
        }
        const match = /^(\d+)(s|m|h|d)$/.exec(key);
        if (!match) return null;
        const amount = Number(match[1]);
        if (!Number.isFinite(amount) || amount <= 0) return null;
        const unitMs = {
            s: 1000,
            m: 60 * 1000,
            h: 60 * 60 * 1000,
            d: 24 * 60 * 60 * 1000
        }[match[2]];
        return amount * unitMs;
    }

    // ============================================
    // TOAST NOTIFICATIONS
    // ============================================

    function getToastContainer() {
        let container = document.querySelector('.vt-toast-container');
        if (!container) {
            container = document.createElement('div');
            container.className = 'vt-toast-container';
            container.setAttribute('aria-live', 'polite');
            container.setAttribute('aria-atomic', 'false');
            document.body.appendChild(container);
        }
        return container;
    }

    function variantToStatusDotClass(variant) {
        switch (variant) {
            case 'success':
                return 'vt-status-dot-ok';
            case 'warning':
                return 'vt-status-dot-warn';
            case 'danger':
                return 'vt-status-dot-error';
            default:
                return 'vt-status-dot-unknown';
        }
    }

    /**
     * Show an accessible Bootstrap 5 toast notification.
     * @param {string} message
     * @param {{ variant?: string, title?: string, delay?: number }} [options]
     * @returns {HTMLElement|null}
     */
    function showToast(message, options = {}) {
        if (typeof document === 'undefined' || !document.body) return null;

        const opts = options || {};
        const variant = normalizeVariant(opts.variant, 'info');
        const title = opts.title ? String(opts.title) : '';
        const delay = typeof opts.delay === 'number' && Number.isFinite(opts.delay) ? opts.delay : 4000;
        const isAssertive = variant === 'danger' || variant === 'warning';

        const container = getToastContainer();
        const toastEl = document.createElement('div');
        toastEl.setAttribute('role', isAssertive ? 'alert' : 'status');
        toastEl.setAttribute('aria-live', isAssertive ? 'assertive' : 'polite');
        toastEl.setAttribute('aria-atomic', 'true');

        if (title) {
            toastEl.className = `toast border-${variant}`;
            const dotClass = variantToStatusDotClass(variant);
            toastEl.innerHTML = `
                <div class="toast-header">
                    <span class="vt-status-dot ${dotClass} me-2" aria-hidden="true"></span>
                    <strong class="me-auto">${escapeHTML(title)}</strong>
                    <button type="button" class="btn-close" data-bs-dismiss="toast" aria-label="Close"></button>
                </div>
                <div class="toast-body">${escapeHTML(message)}</div>
            `;
        } else {
            const isDarkBg = DARK_BG_VARIANTS.has(variant);
            toastEl.className = `toast align-items-center text-bg-${variant} border-0`;
            // Ensure close icon retains high contrast on bright warning/info backgrounds in dark mode.
            const closeBtnAttrs = isDarkBg
                ? 'class="btn-close btn-close-white me-2 m-auto"'
                : 'class="btn-close me-2 m-auto" data-bs-theme="light"';
            toastEl.innerHTML = `
                <div class="d-flex">
                    <div class="toast-body">${escapeHTML(message)}</div>
                    <button type="button" ${closeBtnAttrs} data-bs-dismiss="toast" aria-label="Close"></button>
                </div>
            `;
        }

        container.appendChild(toastEl);

        const bs = getBootstrap();
        if (bs && typeof bs.Toast === 'function') {
            const bsToast = new bs.Toast(toastEl, {
                autohide: delay > 0,
                delay: delay > 0 ? delay : 0
            });
            toastEl.addEventListener('hidden.bs.toast', () => {
                bsToast.dispose();
                toastEl.remove();
            }, { once: true });
            bsToast.show();
        } else {
            // Safe CSS fallback when invoked before Bootstrap JS initializes.
            toastEl.classList.add('show');
            let timerId = null;
            const dismiss = () => {
                if (timerId !== null) {
                    clearTimeout(timerId);
                    timerId = null;
                }
                toastEl.classList.remove('show');
                toastEl.remove();
            };
            const closeBtn = toastEl.querySelector('[data-bs-dismiss="toast"]');
            if (closeBtn) {
                closeBtn.addEventListener('click', dismiss, { once: true });
            }
            if (delay > 0) {
                timerId = setTimeout(dismiss, delay);
            }
        }

        return toastEl;
    }

    // ============================================
    // INLINE ALERTS
    // ============================================

    /**
     * Render a safely escaped Bootstrap 5 alert inside containerEl.
     * @param {HTMLElement|string} containerEl
     * @param {string} message
     * @param {{ variant?: string, dismissible?: boolean, title?: string }} [options]
     * @returns {HTMLElement|null}
     */
    function showInlineAlert(containerEl, message, options = {}) {
        const container = resolveElement(containerEl);
        if (!container) return null;

        const opts = options || {};
        const variant = normalizeVariant(opts.variant, 'danger');
        const dismissible = opts.dismissible !== false;
        const title = opts.title ? String(opts.title) : '';
        const isAssertive = variant === 'danger' || variant === 'warning';

        const alertEl = document.createElement('div');
        alertEl.className = `alert alert-${variant}${dismissible ? ' alert-dismissible fade show' : ''}`;
        alertEl.setAttribute('role', 'alert');
        alertEl.setAttribute('aria-live', isAssertive ? 'assertive' : 'polite');

        const titleHtml = title ? `<strong class="me-1">${escapeHTML(title)}</strong>` : '';
        const closeHtml = dismissible
            ? '<button type="button" class="btn-close" data-bs-dismiss="alert" aria-label="Close"></button>'
            : '';

        alertEl.innerHTML = `${titleHtml}<span>${escapeHTML(message)}</span>${closeHtml}`;

        if (dismissible) {
            const closeBtn = alertEl.querySelector('[data-bs-dismiss="alert"]');
            if (closeBtn) {
                closeBtn.addEventListener('click', () => {
                    const bs = getBootstrap();
                    if (!bs || typeof bs.Alert !== 'function') {
                        alertEl.remove();
                    }
                });
            }
        }

        container.innerHTML = '';
        container.hidden = false;
        container.appendChild(alertEl);
        return alertEl;
    }

    /**
     * Clear any rendered inline alert inside containerEl.
     * @param {HTMLElement|string} containerEl
     */
    function clearInlineAlert(containerEl) {
        const container = resolveElement(containerEl);
        if (!container) return;
        container.innerHTML = '';
    }

    // ============================================
    // REUSABLE CONFIRMATION MODAL
    // ============================================

    let confirmModalState = null;

    function ensureConfirmModal() {
        if (confirmModalState && confirmModalState.modalEl && confirmModalState.modalEl.isConnected) {
            return confirmModalState;
        }

        const existing = document.getElementById('vt-confirm-modal');
        if (existing) {
            existing.remove();
        }

        const modalEl = document.createElement('div');
        modalEl.className = 'modal fade';
        modalEl.id = 'vt-confirm-modal';
        modalEl.tabIndex = -1;
        modalEl.setAttribute('role', 'dialog');
        modalEl.setAttribute('aria-modal', 'true');
        modalEl.setAttribute('aria-labelledby', 'vt-confirm-modal-title');
        modalEl.setAttribute('aria-describedby', 'vt-confirm-modal-message');
        modalEl.setAttribute('aria-hidden', 'true');

        modalEl.innerHTML = `
            <div class="modal-dialog modal-dialog-centered">
                <div class="modal-content">
                    <div class="modal-header">
                        <h2 class="modal-title fs-5" id="vt-confirm-modal-title">Confirm Action</h2>
                        <button type="button" class="btn-close" data-vt-confirm-action="cancel" aria-label="Close"></button>
                    </div>
                    <div class="modal-body">
                        <p class="mb-0" id="vt-confirm-modal-message"></p>
                        <p class="small text-body-secondary mt-2 mb-0" id="vt-confirm-modal-details" hidden></p>
                    </div>
                    <div class="modal-footer">
                        <button type="button" class="btn btn-outline-secondary" data-vt-confirm-action="cancel">Cancel</button>
                        <button type="button" class="btn btn-danger" data-vt-confirm-action="confirm">Confirm</button>
                    </div>
                </div>
            </div>
        `;

        document.body.appendChild(modalEl);

        const state = {
            modalEl,
            titleEl: modalEl.querySelector('#vt-confirm-modal-title'),
            messageEl: modalEl.querySelector('#vt-confirm-modal-message'),
            detailsEl: modalEl.querySelector('#vt-confirm-modal-details'),
            cancelBtn: modalEl.querySelector('.modal-footer [data-vt-confirm-action="cancel"]'),
            confirmBtn: modalEl.querySelector('.modal-footer [data-vt-confirm-action="confirm"]'),
            bsModal: null,
            fallbackBackdrop: null,
            active: null
        };

        function cleanupFallbackUI() {
            modalEl.classList.remove('show');
            modalEl.style.display = 'none';
            modalEl.setAttribute('aria-hidden', 'true');
            if (state.fallbackBackdrop && state.fallbackBackdrop.parentNode) {
                state.fallbackBackdrop.remove();
            }
            state.fallbackBackdrop = null;
        }

        function settleActive(result) {
            const current = state.active;
            if (!current || current.settled) return;
            current.settled = true;
            state.active = null;

            const prevFocus = current.previousFocus;
            if (prevFocus && typeof prevFocus.focus === 'function' && prevFocus.isConnected) {
                try {
                    prevFocus.focus();
                } catch (_) {
                    // Ignore focus errors on non-focusable elements
                }
            }
            current.resolve(Boolean(result));
        }

        function closeWithResult(result) {
            if (!state.active) return;
            state.active.result = Boolean(result);
            if (state.bsModal) {
                state.bsModal.hide();
            } else {
                cleanupFallbackUI();
                settleActive(state.active.result);
            }
        }

        modalEl.addEventListener('click', (event) => {
            if (!state.active) return;
            const actionEl = event.target.closest('[data-vt-confirm-action]');
            if (actionEl) {
                const action = actionEl.getAttribute('data-vt-confirm-action');
                closeWithResult(action === 'confirm');
                return;
            }
            // Fallback backdrop click handling when Bootstrap Modal is not active
            if (!state.bsModal && event.target === modalEl) {
                closeWithResult(false);
            }
        });

        modalEl.addEventListener('keydown', (event) => {
            if (!state.active || state.bsModal) return;
            if (event.key === 'Escape') {
                event.preventDefault();
                closeWithResult(false);
            }
        });

        modalEl.addEventListener('shown.bs.modal', () => {
            if (!state.active) return;
            const focusTarget = state.active.confirmVariant === 'danger' ? state.cancelBtn : state.confirmBtn;
            if (focusTarget && typeof focusTarget.focus === 'function') {
                focusTarget.focus();
            }
        });

        modalEl.addEventListener('hidden.bs.modal', () => {
            const current = state.active;
            if (!current) return;
            settleActive(Boolean(current.result));
        });

        state.closeWithResult = closeWithResult;
        state.cleanupFallbackUI = cleanupFallbackUI;
        state.settleActive = settleActive;

        confirmModalState = state;
        return state;
    }

    /**
     * Show a reusable accessible Bootstrap 5 confirmation dialog.
     * @param {{ title?: string, message?: string, details?: string, confirmLabel?: string, cancelLabel?: string, confirmVariant?: string }} [options]
     * @returns {Promise<boolean>}
     */
    function confirmAction(options = {}) {
        if (typeof document === 'undefined' || !document.body) {
            return Promise.resolve(false);
        }

        const opts = options || {};
        const title = opts.title !== undefined && opts.title !== null ? String(opts.title) : 'Confirm Action';
        const message = opts.message !== undefined && opts.message !== null ? String(opts.message) : '';
        const details = opts.details !== undefined && opts.details !== null ? String(opts.details) : '';
        const confirmLabel = opts.confirmLabel !== undefined && opts.confirmLabel !== null ? String(opts.confirmLabel) : 'Confirm';
        const cancelLabel = opts.cancelLabel !== undefined && opts.cancelLabel !== null ? String(opts.cancelLabel) : 'Cancel';
        const confirmVariant = normalizeVariant(opts.confirmVariant, 'danger');

        const state = ensureConfirmModal();

        // Settle any previous unresolved invocation cleanly before reusing modal.
        if (state.active) {
            state.settleActive(false);
        }

        state.titleEl.textContent = title;
        state.messageEl.textContent = message;
        if (details) {
            state.detailsEl.textContent = details;
            state.detailsEl.hidden = false;
            state.modalEl.setAttribute('aria-describedby', 'vt-confirm-modal-message vt-confirm-modal-details');
        } else {
            state.detailsEl.textContent = '';
            state.detailsEl.hidden = true;
            state.modalEl.setAttribute('aria-describedby', 'vt-confirm-modal-message');
        }
        state.cancelBtn.textContent = cancelLabel;
        state.confirmBtn.textContent = confirmLabel;
        state.confirmBtn.className = `btn btn-${confirmVariant}`;

        const previousFocus = document.activeElement;

        return new Promise((resolve) => {
            state.active = {
                resolve,
                settled: false,
                result: false,
                confirmVariant,
                previousFocus
            };

            const bs = getBootstrap();
            if (bs && typeof bs.Modal === 'function') {
                if (state.fallbackBackdrop) {
                    state.cleanupFallbackUI();
                    state.modalEl.style.display = '';
                }
                state.bsModal = bs.Modal.getOrCreateInstance(state.modalEl, {
                    backdrop: true,
                    keyboard: true,
                    focus: true
                });
                state.bsModal.show();
            } else {
                state.bsModal = null;
                const backdrop = document.createElement('div');
                backdrop.className = 'modal-backdrop fade show';
                document.body.appendChild(backdrop);
                state.fallbackBackdrop = backdrop;

                state.modalEl.style.display = 'block';
                state.modalEl.classList.add('show');
                state.modalEl.setAttribute('role', 'dialog');
                state.modalEl.setAttribute('aria-modal', 'true');
                state.modalEl.removeAttribute('aria-hidden');
                const focusTarget = confirmVariant === 'danger' ? state.cancelBtn : state.confirmBtn;
                if (focusTarget && typeof focusTarget.focus === 'function') {
                    focusTarget.focus();
                }
            }
        });
    }

    // ============================================
    // CLIPBOARD HELPER
    // ============================================

    function fallbackCopyText(value) {
        if (typeof document === 'undefined' || !document.body) return false;
        const textarea = document.createElement('textarea');
        textarea.value = value;
        textarea.setAttribute('readonly', '');
        textarea.setAttribute('aria-hidden', 'true');
        textarea.style.position = 'fixed';
        textarea.style.top = '-9999px';
        textarea.style.left = '-9999px';
        textarea.style.opacity = '0';

        const previousFocus = document.activeElement;
        document.body.appendChild(textarea);

        let copied = false;
        try {
            if (typeof textarea.focus === 'function') {
                textarea.focus({ preventScroll: true });
            }
            textarea.select();
            if (typeof textarea.setSelectionRange === 'function') {
                textarea.setSelectionRange(0, value.length);
            }
            copied = Boolean(document.execCommand && document.execCommand('copy'));
        } catch (_) {
            copied = false;
        } finally {
            textarea.remove();
            if (previousFocus && typeof previousFocus.focus === 'function' && previousFocus.isConnected) {
                try {
                    previousFocus.focus({ preventScroll: true });
                } catch (_) {
                    // Ignore focus restoration errors
                }
            }
        }
        return copied;
    }

    /**
     * Copy text to clipboard with non-HTTPS fallback and optional button feedback.
     * @param {string} text
     * @param {HTMLElement|null} [triggerBtn]
     * @returns {Promise<boolean>}
     */
    async function copyToClipboard(text, triggerBtn = null) {
        const value = String(text ?? '');
        let copied = false;

        if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
            try {
                await navigator.clipboard.writeText(value);
                copied = true;
            } catch (_) {
                copied = fallbackCopyText(value);
            }
        } else {
            copied = fallbackCopyText(value);
        }

        const btn = resolveElement(triggerBtn);
        if (copied && btn) {
            if (copyBtnTimers.has(btn)) {
                clearTimeout(copyBtnTimers.get(btn));
            }
            if (!btn.dataset.vtCopyOrigText) {
                btn.dataset.vtCopyOrigText = btn.textContent;
            }
            btn.textContent = 'Copied!';
            const timerId = setTimeout(() => {
                copyBtnTimers.delete(btn);
                if (btn.dataset.vtCopyOrigText !== undefined) {
                    btn.textContent = btn.dataset.vtCopyOrigText;
                    delete btn.dataset.vtCopyOrigText;
                }
            }, 1500);
            copyBtnTimers.set(btn, timerId);
        }

        return copied;
    }

    // ============================================
    // PER-KEY ABORTCONTROLLER RACE GUARD
    // ============================================

    /**
     * Create a per-key AbortController + sequence token guard to prevent stale async responses.
     */
    function createRequestGuard() {
        const entries = new Map();
        let sequence = 0;

        function createController() {
            if (typeof AbortController === 'function') {
                return new AbortController();
            }
            const signal = { aborted: false };
            return {
                signal,
                abort() {
                    signal.aborted = true;
                }
            };
        }

        function next(key = 'default') {
            const k = String(key);
            const existing = entries.get(k);
            if (existing) {
                try {
                    existing.controller.abort();
                } catch (_) {
                    // Ignore abort errors
                }
            }
            const controller = createController();
            const token = ++sequence;
            entries.set(k, { controller, token });
            return { signal: controller.signal, token };
        }

        function isCurrent(key = 'default', token) {
            const k = String(key);
            const entry = entries.get(k);
            return Boolean(entry && entry.token === token && !entry.controller.signal.aborted);
        }

        function abort(key = 'default') {
            const k = String(key);
            const entry = entries.get(k);
            if (!entry) return;
            try {
                entry.controller.abort();
            } catch (_) {
                // Ignore abort errors
            }
            entries.delete(k);
        }

        function abortAll() {
            for (const entry of entries.values()) {
                try {
                    entry.controller.abort();
                } catch (_) {
                    // Ignore abort errors
                }
            }
            entries.clear();
        }

        return {
            next,
            isCurrent,
            abort,
            abortAll
        };
    }

    // ============================================
    // CHART LOADING OVERLAY
    // ============================================

    /**
     * Toggle an accessible Bootstrap loading spinner overlay inside containerEl.
     * @param {HTMLElement|string} containerEl
     * @param {boolean} isLoading
     */
    function setChartLoading(containerEl, isLoading) {
        const container = resolveElement(containerEl);
        if (!container) return;

        let overlay = null;
        for (const child of Array.from(container.children)) {
            if (child.classList && child.classList.contains('vt-chart-loading')) {
                overlay = child;
                break;
            }
        }

        if (isLoading) {
            if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
                const pos = window.getComputedStyle(container).position;
                if (pos === 'static') {
                    container.style.position = 'relative';
                }
            }

            if (!overlay) {
                overlay = document.createElement('div');
                overlay.className = 'vt-chart-loading';
                overlay.innerHTML = `
                    <div class="spinner-border text-primary" role="status">
                        <span class="visually-hidden">Loading...</span>
                    </div>
                `;
                container.appendChild(overlay);
            }
            overlay.hidden = false;
            container.setAttribute('aria-busy', 'true');
        } else {
            if (overlay) {
                overlay.hidden = true;
            }
            container.removeAttribute('aria-busy');
        }
    }

    // ============================================
    // STANDARDIZED TIME-RANGE TOOLBAR
    // ============================================

    /**
     * Build and manage a standardized Bootstrap 5.3 time-range and display options toolbar.
     * @param {HTMLElement|string} containerEl
     * @param {object} [options]
     */
    function createTimeToolbar(containerEl, options = {}) {
        const container = resolveElement(containerEl);
        if (!container) {
            throw new Error('VaporTrailUI.createTimeToolbar: containerEl is required');
        }

        const opts = options || {};
        const idPrefix = opts.idPrefix ? String(opts.idPrefix) : `vt-tb-${++toolbarCounter}`;
        const filteredPresets = Array.isArray(opts.presets)
            ? opts.presets.map(p => String(p).trim()).filter(p => formatPresetDurationMs(p) !== null)
            : [];
        const presets = filteredPresets.length > 0 ? filteredPresets : ['1h', '6h', '24h', '7d', '30d'];
        const defaultPreset = (opts.defaultPreset && formatPresetDurationMs(opts.defaultPreset) !== null)
            ? String(opts.defaultPreset).trim()
            : (presets[0] || '1h');

        const showGraphMode = opts.showGraphMode !== false;
        const showLogScale = opts.showLogScale !== false;
        const showUncapY = opts.showUncapY !== false;
        const showRawToggle = opts.showRawToggle === true;
        const showAutoRefresh = opts.showAutoRefresh !== false;
        const syncURL = opts.syncURL !== false;
        const onChange = typeof opts.onChange === 'function' ? opts.onChange : null;

        let extraURLParamsFn = typeof opts.extraURLParams === 'function'
            ? opts.extraURLParams
            : (opts.extraURLParams && typeof opts.extraURLParams === 'object'
                ? () => opts.extraURLParams
                : null);

        const initialMode = opts.initialMode === 'line' ? 'line' : 'heatmap';
        const initialAutoRefresh = Number(opts.initialAutoRefreshSec) || 0;

        const state = {
            start: new Date(Date.now() - (formatPresetDurationMs(defaultPreset) || 3600000)),
            end: new Date(),
            activePreset: defaultPreset,
            mode: initialMode,
            logScale: Boolean(opts.initialLogScale),
            uncapY: Boolean(opts.initialUncapY),
            showRaw: Boolean(opts.initialShowRaw),
            autoRefreshSec: AUTO_REFRESH_OPTIONS.some(o => o.value === initialAutoRefresh) ? initialAutoRefresh : 0
        };

        let destroyed = false;
        let refreshTimerId = null;
        let lastRefreshAt = Date.now();

        // Build toolbar DOM
        const presetButtonsHtml = presets.map((preset) => {
            const safePreset = escapeHTML(preset);
            return `<button type="button" class="btn btn-outline-secondary" data-vt-preset="${safePreset}" aria-pressed="false" aria-label="Last ${safePreset}" title="Show last ${safePreset}">${safePreset}</button>`;
        }).join('');

        const hasSecondaryControls = showGraphMode || showLogScale || showUncapY || showRawToggle || showAutoRefresh;
        const safePrefix = escapeHTML(idPrefix);

        const modeHtml = showGraphMode ? `
            <div class="d-flex align-items-center gap-1">
                <label class="form-label mb-0 small text-body-secondary text-nowrap" for="${safePrefix}-mode">Graph Mode</label>
                <select class="form-select form-select-sm" id="${safePrefix}-mode" style="width: auto;">
                    <option value="heatmap">Heatmap</option>
                    <option value="line">Line Chart</option>
                </select>
            </div>
        ` : '';

        const logScaleHtml = showLogScale ? `
            <div class="form-check form-check-inline mb-0">
                <input class="form-check-input" type="checkbox" id="${safePrefix}-log-scale">
                <label class="form-check-label small" for="${safePrefix}-log-scale">Log Scale</label>
            </div>
        ` : '';

        const uncapYHtml = showUncapY ? `
            <div class="form-check form-check-inline mb-0" title="Show full latency spikes without capping Y-axis">
                <input class="form-check-input" type="checkbox" id="${safePrefix}-uncap-y" title="Show full latency spikes without capping Y-axis">
                <label class="form-check-label small" for="${safePrefix}-uncap-y" title="Show full latency spikes without capping Y-axis">Full Y-Axis</label>
            </div>
        ` : '';

        const showRawHtml = showRawToggle ? `
            <div class="form-check form-check-inline mb-0">
                <input class="form-check-input" type="checkbox" id="${safePrefix}-show-raw">
                <label class="form-check-label small" for="${safePrefix}-show-raw">Raw Timings</label>
            </div>
        ` : '';

        const autoRefreshHtml = showAutoRefresh ? `
            <div class="d-flex align-items-center gap-1">
                <label class="form-label mb-0 small text-body-secondary text-nowrap" for="${safePrefix}-auto-refresh">Auto-Refresh</label>
                <select class="form-select form-select-sm" id="${safePrefix}-auto-refresh" style="width: auto;">
                    ${AUTO_REFRESH_OPTIONS.map(opt => `<option value="${opt.value}">${escapeHTML(opt.label)}</option>`).join('')}
                </select>
                <span class="vt-autorefresh-status d-inline-flex align-items-center gap-1 small text-body-secondary text-nowrap" aria-live="polite" hidden>
                    <span class="vt-status-dot" aria-hidden="true"></span>
                    <span class="vt-autorefresh-label"></span>
                </span>
            </div>
        ` : '';

        const toolbarEl = document.createElement('div');
        toolbarEl.className = 'vt-toolbar';
        toolbarEl.setAttribute('role', 'region');
        toolbarEl.setAttribute('aria-label', 'Time range and display controls');

        toolbarEl.innerHTML = `
            <div class="vt-toolbar-group">
                <div class="btn-group btn-group-sm" role="group" aria-label="Time range presets">
                    ${presetButtonsHtml}
                </div>
                <div class="btn-group btn-group-sm" role="group" aria-label="Shift time window">
                    <button type="button" class="btn btn-outline-secondary" data-vt-shift="-1" aria-label="Shift time window earlier" title="Shift time window earlier">&#9664;</button>
                    <button type="button" class="btn btn-outline-secondary" data-vt-shift="1" aria-label="Shift time window later" title="Shift time window later">&#9654;</button>
                </div>
            </div>
            <div class="vt-toolbar-group">
                <div class="d-flex align-items-center gap-1">
                    <label class="form-label mb-0 small text-body-secondary" for="${safePrefix}-start">Start</label>
                    <input type="datetime-local" step="1" class="form-control form-control-sm" id="${safePrefix}-start" style="width: auto;">
                </div>
                <div class="d-flex align-items-center gap-1">
                    <label class="form-label mb-0 small text-body-secondary" for="${safePrefix}-end">End</label>
                    <input type="datetime-local" step="1" class="form-control form-control-sm" id="${safePrefix}-end" style="width: auto;">
                </div>
                <button type="button" class="btn btn-primary btn-sm" data-vt-action="apply">Apply</button>
                <button type="button" class="btn btn-outline-secondary btn-sm" data-vt-action="reset" title="Reset zoom to active preset">Reset</button>
            </div>
            ${hasSecondaryControls ? `
                <div class="vt-toolbar-divider" aria-hidden="true"></div>
                <div class="vt-toolbar-group">
                    ${modeHtml}
                    ${logScaleHtml}
                    ${uncapYHtml}
                    ${showRawHtml}
                    ${autoRefreshHtml}
                </div>
            ` : ''}
            <div class="vt-toolbar-error text-danger small w-100" role="alert" aria-live="assertive" hidden></div>
        `;

        container.innerHTML = '';
        container.appendChild(toolbarEl);

        // Cache DOM references
        const presetButtons = Array.from(toolbarEl.querySelectorAll('[data-vt-preset]'));
        const shiftEarlierBtn = toolbarEl.querySelector('[data-vt-shift="-1"]');
        const shiftLaterBtn = toolbarEl.querySelector('[data-vt-shift="1"]');
        const startInput = queryById(toolbarEl, `${idPrefix}-start`);
        const endInput = queryById(toolbarEl, `${idPrefix}-end`);
        const applyBtn = toolbarEl.querySelector('[data-vt-action="apply"]');
        const resetBtn = toolbarEl.querySelector('[data-vt-action="reset"]');
        const modeSelect = showGraphMode ? queryById(toolbarEl, `${idPrefix}-mode`) : null;
        const logScaleInput = showLogScale ? queryById(toolbarEl, `${idPrefix}-log-scale`) : null;
        const uncapYInput = showUncapY ? queryById(toolbarEl, `${idPrefix}-uncap-y`) : null;
        const showRawInput = showRawToggle ? queryById(toolbarEl, `${idPrefix}-show-raw`) : null;
        const autoRefreshSelect = showAutoRefresh ? queryById(toolbarEl, `${idPrefix}-auto-refresh`) : null;
        const autoRefreshStatus = showAutoRefresh ? toolbarEl.querySelector('.vt-autorefresh-status') : null;
        const autoRefreshDot = autoRefreshStatus ? autoRefreshStatus.querySelector('.vt-status-dot') : null;
        const autoRefreshLabel = autoRefreshStatus ? autoRefreshStatus.querySelector('.vt-autorefresh-label') : null;
        const errorEl = toolbarEl.querySelector('.vt-toolbar-error');

        function getState() {
            return {
                start: new Date(state.start.getTime()),
                end: new Date(state.end.getTime()),
                activePreset: state.activePreset,
                mode: state.mode,
                logScale: state.logScale,
                uncapY: state.uncapY,
                showRaw: state.showRaw,
                autoRefreshSec: state.autoRefreshSec
            };
        }

        function showError(message, invalidStart, invalidEnd) {
            if (errorEl) {
                errorEl.textContent = message;
                errorEl.hidden = false;
            }
            if (startInput) {
                startInput.classList.toggle('is-invalid', Boolean(invalidStart));
            }
            if (endInput) {
                endInput.classList.toggle('is-invalid', Boolean(invalidEnd));
            }
        }

        function clearError() {
            if (errorEl) {
                errorEl.textContent = '';
                errorEl.hidden = true;
            }
            if (startInput) {
                startInput.classList.remove('is-invalid');
            }
            if (endInput) {
                endInput.classList.remove('is-invalid');
            }
        }

        function renderPresetButtons() {
            for (const btn of presetButtons) {
                const isActive = state.activePreset !== null && btn.getAttribute('data-vt-preset') === state.activePreset;
                btn.classList.toggle('btn-primary', isActive);
                btn.classList.toggle('btn-outline-secondary', !isActive);
                btn.setAttribute('aria-pressed', String(isActive));
            }
        }

        function renderAutoRefreshStatus() {
            if (!autoRefreshStatus || !autoRefreshDot || !autoRefreshLabel) return;
            if (state.autoRefreshSec <= 0) {
                autoRefreshStatus.hidden = true;
                autoRefreshStatus.removeAttribute('title');
                return;
            }
            autoRefreshStatus.hidden = false;
            autoRefreshDot.classList.remove('vt-status-dot-ok', 'vt-status-dot-warn', 'vt-status-dot-unknown');
            if (state.activePreset) {
                autoRefreshDot.classList.add('vt-status-dot-ok');
                autoRefreshLabel.textContent = 'Live';
                autoRefreshStatus.title = `Auto-refreshing every ${state.autoRefreshSec}s`;
            } else {
                autoRefreshDot.classList.add('vt-status-dot-warn');
                autoRefreshLabel.textContent = 'Paused';
                autoRefreshStatus.title = 'Auto-refresh paused for custom range; select a preset to resume';
            }
        }

        function renderInputsAndOptions() {
            if (startInput) startInput.value = toLocalISO(state.start);
            if (endInput) endInput.value = toLocalISO(state.end);
            if (modeSelect) modeSelect.value = state.mode;
            if (logScaleInput) logScaleInput.checked = state.logScale;
            if (uncapYInput) uncapYInput.checked = state.uncapY;
            if (showRawInput) showRawInput.checked = state.showRaw;
            if (autoRefreshSelect) autoRefreshSelect.value = String(state.autoRefreshSec);
            renderPresetButtons();
            renderAutoRefreshStatus();
        }

        function buildSyncedURL(start, end) {
            const url = new URL(window.location.href);
            if (typeof extraURLParamsFn === 'function') {
                const extras = extraURLParamsFn() || {};
                for (const [k, v] of Object.entries(extras)) {
                    if (v === null || v === undefined || v === '') {
                        url.searchParams.delete(k);
                    } else {
                        url.searchParams.set(k, String(v));
                    }
                }
            }
            url.searchParams.set('start', start.toISOString());
            url.searchParams.set('end', end.toISOString());
            return url;
        }

        function syncURLState(reason) {
            if (!syncURL || typeof window === 'undefined' || !window.history) return;
            if (!state.start || !state.end) return;

            const url = buildSyncedURL(state.start, state.end);
            const useReplace = reason === 'zoom' || reason === 'pan' || reason === 'refresh';
            const historyState = {
                vtStart: state.start.toISOString(),
                vtEnd: state.end.toISOString(),
                vtPreset: state.activePreset
            };

            if (useReplace) {
                window.history.replaceState(historyState, '', url.toString());
            } else {
                window.history.pushState(historyState, '', url.toString());
            }
        }

        function notifyChange(reason, animate) {
            if (destroyed || !onChange) return;
            onChange(getState(), { reason, animate: Boolean(animate) });
        }

        function stopRefreshTimer() {
            if (refreshTimerId !== null) {
                clearInterval(refreshTimerId);
                refreshTimerId = null;
            }
        }

        function restartRefreshTimer() {
            stopRefreshTimer();
            if (destroyed || state.autoRefreshSec <= 0) {
                renderAutoRefreshStatus();
                return;
            }
            lastRefreshAt = Date.now();
            refreshTimerId = setInterval(() => {
                if (destroyed) {
                    stopRefreshTimer();
                    return;
                }
                if (state.autoRefreshSec <= 0 || !state.activePreset) return;
                if (typeof document !== 'undefined' && document.hidden) return;
                triggerRefresh({ animate: false });
            }, state.autoRefreshSec * 1000);
            renderAutoRefreshStatus();
        }

        function setRange(start, end, setOpts = {}) {
            if (destroyed) return false;
            const parsedStart = parseDateInput(start);
            const parsedEnd = parseDateInput(end);
            if (!parsedStart || !parsedEnd) {
                if (!setOpts.silent) {
                    showError('Please enter valid start and end times.', !parsedStart, !parsedEnd);
                }
                return false;
            }
            if (parsedStart >= parsedEnd) {
                if (!setOpts.silent) {
                    showError('Start time must be earlier than end time.', true, true);
                }
                return false;
            }

            state.start = parsedStart;
            state.end = parsedEnd;
            state.activePreset = setOpts.activePreset !== undefined ? setOpts.activePreset : null;

            clearError();
            renderInputsAndOptions();

            const reason = setOpts.reason || 'zoom';
            if (setOpts.syncURL !== false) {
                syncURLState(reason);
            }
            if (!setOpts.silent) {
                const animate = setOpts.animate !== undefined ? Boolean(setOpts.animate) : false;
                notifyChange(reason, animate);
            }
            return true;
        }

        function applyPreset(preset, presetOpts = {}) {
            if (destroyed) return false;
            const durationMs = formatPresetDurationMs(preset);
            if (!durationMs) return false;

            const end = new Date();
            const start = new Date(end.getTime() - durationMs);
            const reason = presetOpts.reason || 'preset';
            const animate = presetOpts.animate !== undefined ? Boolean(presetOpts.animate) : true;

            state.start = start;
            state.end = end;
            state.activePreset = String(preset).trim();
            lastRefreshAt = end.getTime();

            clearError();
            renderInputsAndOptions();

            if (presetOpts.syncURL !== false) {
                syncURLState(reason);
            }
            if (!presetOpts.silent) {
                notifyChange(reason, animate);
            }
            return true;
        }

        function shiftRange(direction, shiftOpts = {}) {
            if (destroyed) return false;
            const dir = Number(direction);
            if (!Number.isFinite(dir) || dir === 0) return false;

            const durationMs = state.end.getTime() - state.start.getTime();
            if (durationMs <= 0) return false;

            const fraction = typeof shiftOpts.fraction === 'number' && shiftOpts.fraction > 0
                ? shiftOpts.fraction
                : 0.5;
            const sign = dir < 0 ? -1 : 1;
            const deltaMs = Math.max(1000, Math.round(durationMs * fraction)) * sign;

            const nowMs = Date.now();
            let newStartMs = state.start.getTime() + deltaMs;
            let newEndMs = state.end.getTime() + deltaMs;

            // Prevent right-shifting into the future unless the current window is already ahead of now.
            if (sign > 0 && state.end.getTime() <= nowMs && newEndMs > nowMs) {
                newEndMs = nowMs;
                newStartMs = nowMs - durationMs;
            }

            state.start = new Date(newStartMs);
            state.end = new Date(newEndMs);
            state.activePreset = null;

            clearError();
            renderInputsAndOptions();

            const reason = shiftOpts.reason || 'shift';
            if (shiftOpts.syncURL !== false) {
                syncURLState(reason);
            }
            if (!shiftOpts.silent) {
                const animate = shiftOpts.animate !== undefined ? Boolean(shiftOpts.animate) : true;
                notifyChange(reason, animate);
            }
            return true;
        }

        function resetZoom(resetOpts = {}) {
            if (destroyed) return false;
            const targetPreset = state.activePreset || defaultPreset;
            return applyPreset(targetPreset, {
                reason: 'reset',
                animate: resetOpts.animate !== undefined ? Boolean(resetOpts.animate) : true,
                silent: resetOpts.silent,
                syncURL: resetOpts.syncURL
            });
        }

        function setOption(key, value, optOpts = {}) {
            if (destroyed) return;
            switch (key) {
                case 'mode': {
                    const nextMode = value === 'line' ? 'line' : 'heatmap';
                    state.mode = nextMode;
                    if (modeSelect) modeSelect.value = nextMode;
                    if (!optOpts.silent) {
                        notifyChange('mode', optOpts.animate !== undefined ? Boolean(optOpts.animate) : true);
                    }
                    break;
                }
                case 'logScale': {
                    state.logScale = Boolean(value);
                    if (logScaleInput) logScaleInput.checked = state.logScale;
                    if (!optOpts.silent) {
                        notifyChange('option', Boolean(optOpts.animate));
                    }
                    break;
                }
                case 'uncapY': {
                    state.uncapY = Boolean(value);
                    if (uncapYInput) uncapYInput.checked = state.uncapY;
                    if (!optOpts.silent) {
                        notifyChange('option', Boolean(optOpts.animate));
                    }
                    break;
                }
                case 'showRaw': {
                    state.showRaw = Boolean(value);
                    if (showRawInput) showRawInput.checked = state.showRaw;
                    if (!optOpts.silent) {
                        notifyChange('option', Boolean(optOpts.animate));
                    }
                    break;
                }
                case 'autoRefreshSec': {
                    const parsed = Number(value);
                    state.autoRefreshSec = Number.isFinite(parsed) && parsed > 0 ? Math.round(parsed) : 0;
                    if (autoRefreshSelect) {
                        const hasOption = Array.from(autoRefreshSelect.options).some(o => Number(o.value) === state.autoRefreshSec);
                        if (hasOption) {
                            autoRefreshSelect.value = String(state.autoRefreshSec);
                        }
                    }
                    restartRefreshTimer();
                    if (optOpts.notify === true && !optOpts.silent) {
                        notifyChange('option', false);
                    }
                    break;
                }
                default:
                    break;
            }
        }

        function syncFromURL(urlOpts = {}) {
            if (destroyed) return getState();
            let loadedFromURL = false;

            if (typeof window !== 'undefined' && window.location) {
                const params = new URLSearchParams(window.location.search);
                const startParam = params.get('start');
                const endParam = params.get('end');
                if (startParam && endParam) {
                    const start = parseDateInput(startParam);
                    const end = parseDateInput(endParam);
                    if (start && end && start.getTime() < end.getTime()) {
                        state.start = start;
                        state.end = end;
                        state.activePreset = null;
                        loadedFromURL = true;
                    }
                }
            }

            if (!loadedFromURL && urlOpts.fallbackToDefault !== false) {
                const durationMs = formatPresetDurationMs(defaultPreset) || (60 * 60 * 1000);
                const end = new Date();
                const start = new Date(end.getTime() - durationMs);
                state.start = start;
                state.end = end;
                state.activePreset = defaultPreset;
            }

            clearError();
            renderInputsAndOptions();

            if (urlOpts.notify === true) {
                notifyChange(urlOpts.reason || 'popstate', false);
            }
            return getState();
        }

        function setExtraURLParams(fn) {
            if (typeof fn === 'function') {
                extraURLParamsFn = fn;
            } else if (fn && typeof fn === 'object') {
                extraURLParamsFn = () => fn;
            } else {
                extraURLParamsFn = null;
            }
        }

        function triggerRefresh(refreshOpts = {}) {
            if (destroyed) return;
            lastRefreshAt = Date.now();
            if (state.activePreset) {
                const durationMs = formatPresetDurationMs(state.activePreset);
                if (durationMs) {
                    const end = new Date();
                    const start = new Date(end.getTime() - durationMs);
                    state.start = start;
                    state.end = end;
                    clearError();
                    renderInputsAndOptions();
                    if (refreshOpts.syncURL !== false) {
                        syncURLState('refresh');
                    }
                }
            }
            if (!refreshOpts.silent) {
                notifyChange('refresh', Boolean(refreshOpts.animate));
            }
        }

        function applyManualInputs() {
            const startRaw = startInput ? startInput.value.trim() : '';
            const endRaw = endInput ? endInput.value.trim() : '';

            if (!startRaw || !endRaw) {
                showError('Please enter both a start and end time.', !startRaw, !endRaw);
                return;
            }

            const start = parseDateInput(startRaw);
            const end = parseDateInput(endRaw);
            if (!start || !end) {
                showError('Please enter valid start and end times.', !start, !end);
                return;
            }

            if (start >= end) {
                showError('Start time must be earlier than end time.', true, true);
                return;
            }

            state.start = start;
            state.end = end;
            state.activePreset = null;
            clearError();
            renderInputsAndOptions();
            syncURLState('manual');
            notifyChange('manual', true);
        }

        // Event bindings
        for (const btn of presetButtons) {
            btn.addEventListener('click', () => {
                const preset = btn.getAttribute('data-vt-preset');
                if (preset) {
                    applyPreset(preset);
                }
            });
        }

        if (shiftEarlierBtn) {
            shiftEarlierBtn.addEventListener('click', () => shiftRange(-1));
        }
        if (shiftLaterBtn) {
            shiftLaterBtn.addEventListener('click', () => shiftRange(1));
        }
        if (applyBtn) {
            applyBtn.addEventListener('click', applyManualInputs);
        }
        if (resetBtn) {
            resetBtn.addEventListener('click', () => resetZoom());
        }

        const handleInputKeydown = (event) => {
            if (event.key === 'Enter') {
                event.preventDefault();
                applyManualInputs();
            }
        };
        const handleInputEdit = () => clearError();

        if (startInput) {
            startInput.addEventListener('keydown', handleInputKeydown);
            startInput.addEventListener('input', handleInputEdit);
        }
        if (endInput) {
            endInput.addEventListener('keydown', handleInputKeydown);
            endInput.addEventListener('input', handleInputEdit);
        }

        if (modeSelect) {
            modeSelect.addEventListener('change', () => setOption('mode', modeSelect.value));
        }
        if (logScaleInput) {
            logScaleInput.addEventListener('change', () => setOption('logScale', logScaleInput.checked));
        }
        if (uncapYInput) {
            uncapYInput.addEventListener('change', () => setOption('uncapY', uncapYInput.checked));
        }
        if (showRawInput) {
            showRawInput.addEventListener('change', () => setOption('showRaw', showRawInput.checked));
        }
        if (autoRefreshSelect) {
            autoRefreshSelect.addEventListener('change', () => {
                setOption('autoRefreshSec', Number(autoRefreshSelect.value) || 0);
            });
        }

        const handlePopState = () => {
            if (destroyed || !syncURL) return;
            syncFromURL({ notify: true, reason: 'popstate', fallbackToDefault: true });
        };

        const handleVisibilityChange = () => {
            if (destroyed || typeof document === 'undefined' || document.hidden) return;
            if (state.autoRefreshSec > 0 && state.activePreset) {
                const elapsedMs = Date.now() - lastRefreshAt;
                if (elapsedMs >= state.autoRefreshSec * 1000) {
                    triggerRefresh({ animate: false });
                }
            }
        };

        if (syncURL && typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
            window.addEventListener('popstate', handlePopState);
        }
        if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
            document.addEventListener('visibilitychange', handleVisibilityChange);
        }

        function destroy() {
            if (destroyed) return;
            destroyed = true;
            stopRefreshTimer();
            if (syncURL && typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
                window.removeEventListener('popstate', handlePopState);
            }
            if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
                document.removeEventListener('visibilitychange', handleVisibilityChange);
            }
            if (toolbarEl.parentNode) {
                toolbarEl.remove();
            }
        }

        // Initial state sync from URL (when enabled) or defaultPreset
        if (syncURL) {
            syncFromURL({ notify: false, fallbackToDefault: true });
        } else {
            renderInputsAndOptions();
        }
        if (state.autoRefreshSec > 0) {
            restartRefreshTimer();
        }

        return {
            getState,
            setRange,
            applyPreset,
            shiftRange,
            resetZoom,
            setOption,
            syncFromURL,
            setExtraURLParams,
            triggerRefresh,
            destroy
        };
    }

    // ============================================
    // PUBLIC API & VAPORTRAIL FALLBACK
    // ============================================

    const VaporTrailUI = {
        escapeHTML,
        toLocalISO,
        formatPresetDurationMs,
        showToast,
        showInlineAlert,
        clearInlineAlert,
        confirmAction,
        copyToClipboard,
        createRequestGuard,
        setChartLoading,
        createTimeToolbar
    };

    if (typeof window !== 'undefined') {
        window.VaporTrailUI = VaporTrailUI;
        if (typeof VaporTrail !== 'undefined' && VaporTrail) {
            if (typeof VaporTrail.escapeHTML !== 'function') {
                VaporTrail.escapeHTML = escapeHTML;
            }
            if (!window.VaporTrail) {
                window.VaporTrail = VaporTrail;
            }
        } else if (!window.VaporTrail) {
            window.VaporTrail = { escapeHTML };
        } else if (typeof window.VaporTrail.escapeHTML !== 'function') {
            window.VaporTrail.escapeHTML = escapeHTML;
        }
    } else if (globalScope) {
        globalScope.VaporTrailUI = VaporTrailUI;
        if (!globalScope.VaporTrail) {
            globalScope.VaporTrail = { escapeHTML };
        }
    }
})(typeof window !== 'undefined' ? window : globalThis);
