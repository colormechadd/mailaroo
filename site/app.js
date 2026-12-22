(() => {
  "use strict";

  /* ========================================================================
     1. Mobile Navigation Toggle
     ======================================================================== */
  const header = document.getElementById("site-header");
  const navToggle = document.getElementById("nav-toggle");
  if (header && navToggle) {
    navToggle.addEventListener("click", () => {
      const open = header.classList.toggle("nav-open");
      navToggle.setAttribute("aria-expanded", String(open));
      navToggle.textContent = open ? "CLOSE" : "MENU";
    });
    header.querySelectorAll(".nav-links a").forEach((link) => {
      link.addEventListener("click", () => {
        header.classList.remove("nav-open");
        navToggle.setAttribute("aria-expanded", "false");
        navToggle.textContent = "MENU";
      });
    });
  }

  /* ========================================================================
     2. Interactive X-Ray Privacy Lab (Tracking Pixels + HMAC Image Proxy)
     ======================================================================== */
  const btnRaw = document.getElementById("btn-mode-raw");
  const btnSafe = document.getElementById("btn-mode-safe");
  const sandboxBar = document.getElementById("sandbox-bar");
  const sandboxLabel = document.getElementById("sandbox-label");
  const heroImgBadge = document.getElementById("hero-img-badge");
  const statPixels = document.getElementById("stat-pixels");
  const statPixelsLbl = document.getElementById("stat-pixels-lbl");
  const statProxy = document.getElementById("stat-proxy");
  const statIp = document.getElementById("stat-ip");
  const labCode = document.getElementById("lab-code");
  const labFootnote = document.getElementById("lab-footnote");

  const RAW_CODE_HTML = [
    '<span class="tok-comment">&lt;!-- Unprotected HTML hits third-party trackers on open --&gt;</span>',
    '<span class="tok-tag">&lt;img</span> <span class="tok-attr">src</span>=<span class="tok-str">"https://cdn.sock-empire.example/hero.jpg"</span> <span class="tok-tag">/&gt;</span>',
    '<span class="tok-comment">&lt;!-- Leak #1: 1x1 pixel reports your IP &amp; open timestamp --&gt;</span>',
    '<span class="tok-tag">&lt;img</span> <span class="tok-attr">width</span>=<span class="tok-str">"1"</span> <span class="tok-attr">height</span>=<span class="tok-str">"1"</span> <span class="tok-attr">src</span>=<span class="tok-str">"https://trk.klaviyo.com/open/u8912"</span> <span class="tok-tag">/&gt;</span>',
    '<span class="tok-comment">&lt;!-- Leak #2: CSS zero-pixel beacon --&gt;</span>',
    '<span class="tok-tag">&lt;img</span> <span class="tok-attr">style</span>=<span class="tok-str">"width:0px;height:0px"</span> <span class="tok-attr">src</span>=<span class="tok-str">"https://track.hubspot.com/px.gif"</span> <span class="tok-tag">/&gt;</span>',
    '<span class="tok-comment">&lt;!-- Leak #3: Known campaign open-tracker domain --&gt;</span>',
    '<span class="tok-tag">&lt;img</span> <span class="tok-attr">src</span>=<span class="tok-str">"https://opens.campaign-archive.com/e/77a"</span> <span class="tok-tag">/&gt;</span>',
  ].join("\n");

  const SAFE_CODE_HTML = [
    '<span class="tok-comment">&lt;!-- Wrapped in &lt;iframe sandbox="allow-same-origin"&gt; (no scripts) --&gt;</span>',
    '<span class="tok-comment">&lt;!-- External image rewritten to HKDF/HMAC-SHA256 SSRF-safe proxy --&gt;</span>',
    '<span class="tok-tag">&lt;img</span> <span class="tok-attr">src</span>=<span class="tok-safe">"/proxy/image?u=aHR0cHM6Ly9jZG4u...&amp;sig=9f2c8b4e"</span> <span class="tok-tag">/&gt;</span>',
    '<span class="tok-comment">&lt;!-- Removed during strip_tracking_pixels before storage --&gt;</span>',
    '<span class="tok-del">&lt;img width="1" height="1" src="https://trk.klaviyo.com/open/u8912" /&gt;</span>',
    '<span class="tok-del">&lt;img style="width:0px;height:0px" src="https://track.hubspot.com/px.gif" /&gt;</span>',
    '<span class="tok-del">&lt;img src="https://opens.campaign-archive.com/e/77a" /&gt;</span>',
    '<span class="tok-str">// Result: 3 pixels removed, original .eml archived safely</span>',
  ].join("\n");

  function setPrivacyMode(isSafe) {
    if (!btnRaw || !btnSafe) return;
    btnRaw.setAttribute("aria-pressed", String(!isSafe));
    btnSafe.setAttribute("aria-pressed", String(isSafe));

    sandboxBar.className = "mock-sandbox-bar " + (isSafe ? "mock-sandbox-bar--safe" : "mock-sandbox-bar--raw");
    sandboxLabel.textContent = isSafe
      ? "IFRAME SANDBOX: allow-same-origin (NO SCRIPTS) + BLUEMONDAY SANITIZED"
      : "UNPROTECTED RENDER: DIRECT BROWSER FETCHES TO SENDER & TRACKER SERVERS";

    heroImgBadge.className = "mock-img-badge " + (isSafe ? "mock-img-badge--proxied" : "mock-img-badge--leaked");
    heroImgBadge.textContent = isSafe
      ? "/proxy/image?u=aHR0cHM6Ly9jZG4uc29jay1lbXBpcmU...&sig=9f2c8b4e"
      : "DIRECT FETCH → https://cdn.sock-empire.example/hero.jpg (LEAKS YOUR IP)";

    document.querySelectorAll("[data-pixel]").forEach((pill) => {
      pill.classList.toggle("pixel-pill--zapped", isSafe);
      const tag = pill.querySelector("[data-pixel-tag]");
      if (tag) {
        tag.className = "pixel-tag " + (isSafe ? "pixel-tag--zapped" : "pixel-tag--danger");
        tag.textContent = isSafe ? "STRIPPED" : "FIRING";
      }
    });

    if (isSafe) {
      statPixels.textContent = "3 / 3";
      statPixels.className = "lab-stat-num lab-stat-num--lime";
      statPixelsLbl.textContent = "Pixels Vaporized";
      statProxy.textContent = "100%";
      statProxy.className = "lab-stat-num lab-stat-num--teal";
      statIp.textContent = "0";
      statIp.className = "lab-stat-num lab-stat-num--lime";
      labCode.innerHTML = SAFE_CODE_HTML;
      labFootnote.innerHTML =
        'Before stripping, MAILAROO archives the untouched original <code>.eml</code> in storage and logs every removed pixel URL + detection method (<code>dimension</code>, <code>style_dimension</code>, <code>domain</code>) in the pipeline trace.';
    } else {
      statPixels.textContent = "0 / 3";
      statPixels.className = "lab-stat-num lab-stat-num--red";
      statPixelsLbl.textContent = "Trackers Blocked";
      statProxy.textContent = "0%";
      statProxy.className = "lab-stat-num lab-stat-num--red";
      statIp.textContent = "4";
      statIp.className = "lab-stat-num lab-stat-num--red";
      labCode.innerHTML = RAW_CODE_HTML;
      labFootnote.innerHTML =
        "Without MAILAROO, opening this message fires <strong>4 direct HTTP requests</strong> from your browser—leaking your home/VPN IP, User-Agent, and exact read time to Klaviyo, HubSpot, Campaign Archive, and the sender's CDN.";
    }
  }

  if (btnRaw && btnSafe) {
    btnRaw.addEventListener("click", () => setPrivacyMode(false));
    btnSafe.addEventListener("click", () => setPrivacyMode(true));
    setPrivacyMode(true);
  }

  /* ========================================================================
     3. Interactive Pipeline Flight Recorder
     ======================================================================== */
  const SCENARIOS = {
    clean: {
      subject: "Invoice #4821 — Acme Cloud Hosting",
      meta: "From: billing@acmecloud.example  →  Mailbox: Finance  ·  Final: INBOX",
      badges: [
        { text: "12 PASSED", cls: "rec-badge--pass" },
        { text: "1 SKIPPED", cls: "" },
        { text: "42ms TOTAL", cls: "rec-badge--time" },
      ],
      defaultStep: 6,
      steps: [
        {
          stage: "connect",
          name: "ip_block",
          status: "pass",
          ms: "1ms",
          desc: "Remote IP checked against persistent IP block list before accepting SMTP commands.",
          details: { remote_ip: "198.51.100.42", blocked: false },
        },
        {
          stage: "connect",
          name: "ip_rate_limit",
          status: "pass",
          ms: "0ms",
          desc: "Per-IP connection token bucket verified within configured connections-per-minute threshold.",
          details: { remote_ip: "198.51.100.42", remaining_tokens: 19 },
        },
        {
          stage: "connect",
          name: "rbl",
          status: "pass",
          ms: "11ms",
          desc: "Checked sending IP against configured DNS real-time blackhole lists.",
          details: { zones: ["zen.spamhaus.org"], listed: false },
        },
        {
          stage: "rcpt_to",
          name: "from_address_block",
          status: "pass",
          ms: "1ms",
          desc: "Confirmed envelope sender does not match any per-mailbox regex block rules.",
          details: { mailbox: "Finance", envelope_from: "billing@acmecloud.example", matched_rule: null },
        },
        {
          stage: "data",
          name: "validate_sender",
          status: "pass",
          ms: "14ms",
          desc: "Authenticated SPF, DKIM signature, and DMARC domain alignment.",
          details: {
            spf: "pass",
            dkim: "pass (selector=s2026, d=acmecloud.example)",
            dmarc: "pass (policy=reject, aligned=true)",
          },
        },
        {
          stage: "data",
          name: "check_spam",
          status: "pass",
          ms: "9ms",
          desc: "Scored message via rspamd; below quarantine threshold (5.0).",
          details: { score: 0.4, threshold: 5.0, action: "no action" },
        },
        {
          stage: "data",
          name: "strip_tracking_pixels",
          status: "pass",
          ms: "2ms",
          desc: "Detected and removed 1 hidden tracking pixel at ingest time; archived untouched raw .eml.",
          details: {
            removed: 1,
            pixels: [{ src: "https://sendgrid.net/wf/open?upn=9a8c...", method: "domain" }],
            original_key: "0195c8.../original.eml.zst",
          },
        },
        {
          stage: "data",
          name: "deliver",
          status: "pass",
          ms: "2ms",
          desc: "Compressed with ZSTD, persisted to storage, and inserted row in initial QUARANTINED state.",
          details: { compression: "zstd", initial_status: "QUARANTINED", thread_matched: false },
        },
        {
          stage: "data",
          name: "apply_filter_rules",
          status: "pass",
          ms: "1ms",
          desc: "Evaluated mailbox filter rules in ascending priority order.",
          details: { matched_rule: "Star Invoices", priority: 10, actions: ["star"] },
        },
        {
          stage: "data",
          name: "finalize",
          status: "pass",
          ms: "1ms",
          desc: "Atomically transitioned email from QUARANTINED to its final mailbox status.",
          details: { final_status: "INBOX", is_starred: true },
        },
        {
          stage: "data",
          name: "notify",
          status: "pass",
          ms: "0ms",
          desc: "Broadcast real-time SSE new-mail event to all users assigned to the Finance mailbox.",
          details: { sse_recipients: ["alice", "bob"] },
        },
        {
          stage: "async",
          name: "classify_email",
          status: "pass",
          ms: "218ms",
          desc: "Optional async LLM worker categorized the delivered message without delaying SMTP accept.",
          details: { provider: "gemini", category: "finance", async: true },
        },
      ],
    },

    quarantine: {
      subject: "LAST CHANCE!! 85% OFF CRYPTO VITAMINS",
      meta: "From: promo@bulk-mailer.example  →  Mailbox: Alice Inbox  ·  Final: QUARANTINED",
      badges: [
        { text: "1 QUARANTINED", cls: "rec-badge--quarantine" },
        { text: "3 PIXELS STRIPPED", cls: "rec-badge--pass" },
        { text: "58ms TOTAL", cls: "rec-badge--time" },
      ],
      defaultStep: 4,
      steps: [
        {
          stage: "connect",
          name: "ip_block",
          status: "pass",
          ms: "1ms",
          desc: "Sender IP not on local block list.",
          details: { remote_ip: "203.0.113.88", blocked: false },
        },
        {
          stage: "connect",
          name: "rbl",
          status: "pass",
          ms: "15ms",
          desc: "IP was not listed on Spamhaus ZEN at connect time.",
          details: { zones: ["zen.spamhaus.org"], listed: false },
        },
        {
          stage: "rcpt_to",
          name: "from_address_block",
          status: "pass",
          ms: "1ms",
          desc: "Envelope sender not explicitly blocked by mailbox rules.",
          details: { envelope_from: "promo@bulk-mailer.example", matched_rule: null },
        },
        {
          stage: "data",
          name: "validate_sender",
          status: "pass",
          ms: "12ms",
          desc: "Sender had valid SPF and DKIM (many spammers do!), so content scoring caught it next.",
          details: { spf: "pass", dkim: "pass", dmarc: "pass (p=none)" },
        },
        {
          stage: "data",
          name: "check_spam",
          status: "quarantined",
          ms: "21ms",
          desc: "Rspamd score exceeded MAILAROO_SPAM_QUARANTINE_THRESHOLD (5.0) — flagged for Quarantine.",
          details: {
            score: 6.4,
            threshold: 5.0,
            symbols: ["BAYES_SPAM", "HTML_SHORT_LINK_IMG_2", "SUBJ_ALL_CAPS"],
            decision: "quarantine",
          },
        },
        {
          stage: "data",
          name: "strip_tracking_pixels",
          status: "pass",
          ms: "3ms",
          desc: "Still stripped 3 tracking pixels before storing, so even inspecting Quarantine is safe.",
          details: {
            removed: 3,
            methods: ["dimension", "style_dimension", "domain"],
          },
        },
        {
          stage: "data",
          name: "deliver",
          status: "pass",
          ms: "3ms",
          desc: "Stored compressed email safely in QUARANTINED state.",
          details: { initial_status: "QUARANTINED", storage: "s3://mailaroo-blobs/..." },
        },
        {
          stage: "data",
          name: "finalize",
          status: "quarantined",
          ms: "2ms",
          desc: "Kept message in QUARANTINED folder instead of INBOX; user can review or train rspamd as spam/ham.",
          details: { final_status: "QUARANTINED", reason: "check_spam score 6.4 >= 5.0" },
        },
      ],
    },

    rejected: {
      subject: "Action Required: Wire Transfer Verification",
      meta: "From: ceo@bank-spoof.example  →  SMTP 550 REJECTED (Audit Trail Preserved)",
      badges: [
        { text: "SMTP 550 REJECT", cls: "rec-badge--fail" },
        { text: "DMARC FAIL", cls: "rec-badge--fail" },
        { text: "19ms TOTAL", cls: "rec-badge--time" },
      ],
      defaultStep: 3,
      steps: [
        {
          stage: "connect",
          name: "ip_block",
          status: "pass",
          ms: "1ms",
          desc: "Buffered pre-data check recorded even if later stages reject the message.",
          details: { remote_ip: "192.0.2.211", blocked: false },
        },
        {
          stage: "connect",
          name: "ip_rate_limit",
          status: "pass",
          ms: "0ms",
          desc: "Connection allowed within per-IP rate limit.",
          details: { remote_ip: "192.0.2.211", status: "ok" },
        },
        {
          stage: "rcpt_to",
          name: "from_address_block",
          status: "pass",
          ms: "1ms",
          desc: "Recipient matched mapping for Alice Inbox; envelope sender proceeded to DATA.",
          details: { matched_mapping: "^alice@example\\.com$", priority: 10 },
        },
        {
          stage: "data",
          name: "validate_sender",
          status: "fail",
          ms: "17ms",
          desc: "SPF failed, DKIM missing, and bank-spoof.example publishes DMARC p=reject. Rejected with SMTP 550.",
          details: {
            spf: "fail (ip 192.0.2.211 unauthorized)",
            dkim: "none",
            dmarc: "fail (policy=reject)",
            smtp_code: 550,
            ingestion_status: "rejected",
          },
        },
      ],
    },

    outbound: {
      subject: "Re: Quarterly Roadmap Draft",
      meta: "From: alice@example.com  →  To: old-address@partner.example  ·  VERP Matched Bounce",
      badges: [
        { text: "DKIM SIGNED", cls: "rec-badge--pass" },
        { text: "VERP BOUNCED", cls: "rec-badge--fail" },
        { text: "2 ATTEMPTS", cls: "rec-badge--time" },
      ],
      defaultStep: 2,
      steps: [
        {
          stage: "queue",
          name: "enqueue_and_dkim_sign",
          status: "pass",
          ms: "4ms",
          desc: "Authorized alice@example.com, decrypted domain RSA key (AES-256-GCM), signed DKIM, and assigned VERP envelope sender.",
          details: {
            verp_mail_from: "bounces+0195c8f2-7a31-7c90@example.com",
            dkim_selector: "mailaroo",
            mx_target: "mx1.partner.example:25",
          },
        },
        {
          stage: "attempt #1",
          name: "mx_delivery_attempt",
          status: "deferred",
          ms: "312ms",
          desc: "Remote MX returned temporary 451 greylisting deferral; scheduled automatic exponential backoff (5m → 30m → 2h → 8h → 24h).",
          details: { smtp_response: "451 4.7.1 Try again later", next_retry_in: "5m" },
        },
        {
          stage: "attempt #2",
          name: "mx_delivery_attempt",
          status: "pass",
          ms: "194ms",
          desc: "Remote MX accepted message at SMTP time, then later emitted an async Delivery Status Notification.",
          details: { smtp_response: "250 2.0.0 Ok: queued as 9F1C2", tls: "STARTTLS TLSv1.3" },
        },
        {
          stage: "dsn",
          name: "parse_dsn (verp_bounce)",
          status: "bounced",
          ms: "6ms",
          desc: "Inbound bounce to bounces+0195c8f2-7a31-7c90@example.com was parsed and correlated directly to this Sent email—without cluttering Alice's inbox.",
          details: {
            matched_job_id: "0195c8f2-7a31-7c90",
            diagnostic_code: "550 5.1.1 User unknown in virtual mailbox table",
            attempt_status: "BOUNCED",
          },
        },
      ],
    },
  };

  const recSubject = document.getElementById("rec-subject");
  const recMeta = document.getElementById("rec-meta");
  const recBadges = document.getElementById("rec-badges");
  const recSteps = document.getElementById("rec-steps");
  const detailKicker = document.getElementById("detail-kicker");
  const detailTitle = document.getElementById("detail-title");
  const detailDesc = document.getElementById("detail-desc");
  const detailJson = document.getElementById("detail-json");

  let activeScenarioKey = "clean";
  let activeStepIndex = 0;

  function renderStepDetail(scenario, idx) {
    activeStepIndex = idx;
    const step = scenario.steps[idx];
    if (!step) return;

    recSteps.querySelectorAll(".step-row").forEach((btn, i) => {
      btn.setAttribute("aria-current", String(i === idx));
    });

    detailKicker.textContent = `STAGE: ${step.stage.toUpperCase()}  //  STATUS: ${step.status.toUpperCase()}  //  ${step.ms}`;
    detailTitle.textContent = step.name;
    detailDesc.textContent = step.desc;
    detailJson.textContent = JSON.stringify(step.details, null, 2);
  }

  function renderScenario(key) {
    const scenario = SCENARIOS[key];
    if (!scenario || !recSteps) return;
    activeScenarioKey = key;

    document.querySelectorAll("[data-scenario]").forEach((tab) => {
      tab.setAttribute("aria-selected", String(tab.dataset.scenario === key));
    });

    recSubject.textContent = scenario.subject;
    recMeta.textContent = scenario.meta;

    recBadges.innerHTML = "";
    scenario.badges.forEach((b) => {
      const span = document.createElement("span");
      span.className = "rec-badge " + b.cls;
      span.textContent = b.text;
      recBadges.appendChild(span);
    });

    recSteps.innerHTML = "";
    scenario.steps.forEach((step, idx) => {
      const row = document.createElement("button");
      row.type = "button";
      row.className = "step-row";

      const stageEl = document.createElement("span");
      stageEl.className = "step-stage";
      stageEl.textContent = step.stage;

      const nameEl = document.createElement("span");
      nameEl.className = "step-name";
      nameEl.textContent = step.name;

      const msEl = document.createElement("span");
      msEl.className = "step-ms";
      msEl.textContent = step.ms;

      const chipEl = document.createElement("span");
      chipEl.className = `status-chip status-chip--${step.status}`;
      chipEl.textContent = step.status;

      row.append(stageEl, nameEl, msEl, chipEl);
      row.addEventListener("click", () => renderStepDetail(scenario, idx));
      recSteps.appendChild(row);
    });

    renderStepDetail(scenario, scenario.defaultStep || 0);
  }

  document.querySelectorAll("[data-scenario]").forEach((tab) => {
    tab.addEventListener("click", () => renderScenario(tab.dataset.scenario));
  });
  renderScenario(activeScenarioKey);

  /* ========================================================================
     4. Interactive Decoupled Mailbox & Regex Routing Playground
     ======================================================================== */
  const ROUTES = [
    {
      priority: 20,
      patternStr: "^alice\\+github@example\\.com$",
      regex: /^alice\+github@example\.com$/i,
      mailbox: "Projects",
      users: ["alice"],
      senders: ["alice+github@example.com (alice)"],
      note: "Higher priority (20) beats Alice's general rule (10), cleanly siphoning GitHub alerts into its own Projects mailbox with separate filters.",
    },
    {
      priority: 10,
      patternStr: "^alice(\\+.*)?@example\\.com$",
      regex: /^alice(\+.*)?@example\.com$/i,
      mailbox: "Alice Inbox",
      users: ["alice"],
      senders: ["alice@example.com (alice)", "alice+shop@example.com (alice)"],
      note: "Matches alice@example.com and unlimited plus-addressed aliases (like alice+shop@). Sending addresses remain explicitly authorized.",
    },
    {
      priority: 10,
      patternStr: "^(support|billing)@example\\.com$",
      regex: /^(support|billing)@example\.com$/i,
      mailbox: "Team Support (Shared)",
      users: ["alice", "bob", "admin"],
      senders: ["support@example.com (alice, bob)", "billing@example.com (admin)"],
      note: "One shared mailbox, three separate user logins. Everyone sees live threads & SSE pushes; bob can send as support@ while only admin can send as billing@.",
    },
    {
      priority: 0,
      patternStr: "^.*@example\\.com$",
      regex: /^.*@example\.com$/i,
      mailbox: "CatchAll",
      users: ["catchall", "admin"],
      senders: ["(none — receive-only catch-all)"],
      note: "Lowest priority (0) acts as a domain catch-all. Because Sending Addresses are separate from Address Mappings, this mailbox stays strictly receive-only.",
    },
  ];

  const rcptInput = document.getElementById("rcpt-input");
  const mappingTable = document.getElementById("mapping-table");
  const routerVerdict = document.getElementById("router-verdict");
  const verdictKicker = document.getElementById("verdict-kicker");
  const verdictMailbox = document.getElementById("verdict-mailbox");
  const verdictUsers = document.getElementById("verdict-users");
  const verdictSenders = document.getElementById("verdict-senders");
  const verdictNote = document.getElementById("verdict-note");

  function evaluateRoute(address) {
    if (!mappingTable) return;
    const trimmed = address.trim();
    const matchedIdx = ROUTES.findIndex((r) => r.regex.test(trimmed));

    mappingTable.innerHTML = "";
    ROUTES.forEach((route, idx) => {
      const row = document.createElement("div");
      row.className = "mapping-row" + (idx === matchedIdx ? " mapping-row--matched" : "");

      const prio = document.createElement("span");
      prio.className = "mapping-prio";
      prio.textContent = `PRIO ${route.priority}`;

      const pat = document.createElement("span");
      pat.className = "mapping-pattern";
      pat.textContent = route.patternStr;

      const target = document.createElement("span");
      target.className = "mapping-target";
      target.textContent = idx === matchedIdx ? `✓ ${route.mailbox}` : route.mailbox;

      row.append(prio, pat, target);
      mappingTable.appendChild(row);
    });

    verdictUsers.innerHTML = "";
    verdictSenders.innerHTML = "";

    if (matchedIdx === -1) {
      routerVerdict.className = "result-verdict result-verdict--reject";
      verdictKicker.textContent = "NO MATCH — REJECTED AT SMTP RCPT TO";
      verdictMailbox.textContent = "550 Recipient Not Found";

      const emptyUser = document.createElement("span");
      emptyUser.className = "user-pill";
      emptyUser.textContent = "No mailbox delivered";
      verdictUsers.appendChild(emptyUser);

      const emptySender = document.createElement("span");
      emptySender.className = "user-pill user-pill--sender";
      emptySender.textContent = "—";
      verdictSenders.appendChild(emptySender);

      verdictNote.textContent =
        "Because no active regex mapping matched this recipient, MAILAROO rejects it cleanly during RCPT TO (550) before wasting bandwidth on message DATA.";
      return;
    }

    const match = ROUTES[matchedIdx];
    routerVerdict.className = "result-verdict";
    verdictKicker.textContent = `MATCHED PRIO ${match.priority} → ROUTED TO MAILBOX`;
    verdictMailbox.textContent = match.mailbox;

    match.users.forEach((u) => {
      const pill = document.createElement("span");
      pill.className = "user-pill";
      pill.textContent = `@${u}`;
      verdictUsers.appendChild(pill);
    });

    match.senders.forEach((s) => {
      const pill = document.createElement("span");
      pill.className = "user-pill user-pill--sender";
      pill.textContent = s;
      verdictSenders.appendChild(pill);
    });

    verdictNote.textContent = match.note;
  }

  if (rcptInput) {
    rcptInput.addEventListener("input", () => evaluateRoute(rcptInput.value));
    document.querySelectorAll("[data-addr]").forEach((chip) => {
      chip.addEventListener("click", () => {
        rcptInput.value = chip.dataset.addr;
        evaluateRoute(rcptInput.value);
      });
    });
    evaluateRoute(rcptInput.value);
  }

  /* ========================================================================
     5. Easy Setup Tabs, Copy Button & Live DNS Recheck Preview
     ======================================================================== */
  const SETUP_SNIPPETS = {
    binary: `# 1. Launch MAILAROO — single binary, zero external dependencies
#    Auto-creates ./data/mailaroo.db (pure-Go SQLite), runs embedded migrations,
#    and generates + persists a 32-byte CSRF key at ./data/csrf.key (mode 0600)
./mailaroo

# 2. Bootstrap domains, users, mailboxes & regex routes in one shot
./mailaroo admin initial-config mailaroo.example.yaml`,

    docker: `# 1. Optional: set a 32-byte DKIM key (CSRF key auto-generates if omitted)
export MAILAROO_DKIM_ENCRYPTION_KEY="$(openssl rand -base64 32)"

# 2. Boot PostgreSQL 18, auto-run embedded migrations, and launch MAILAROO
docker compose up -d

# 3. Bootstrap domains, users, mailboxes & regex routes in one shot
docker compose exec app ./mailaroo admin initial-config /app/data/mailaroo.yaml`,

    yaml: `# mailaroo.example.yaml — declarative, idempotent bootstrap
domains:
  - domain: example.com
    selector: mailaroo

users:
  - username: admin
    password: changeme
    is_admin: true
  - username: alice
    password: alice-secret

mailboxes:
  - name: Inbox
    users: [admin, alice]
    address_mappings:
      - pattern: '^alice(\\+.*)?@example\\.com$'
        priority: 10
    sending_addresses:
      - user: alice
        address: alice@example.com
        display_name: Alice Smith

  - name: Projects
    users: [alice]
    address_mappings:
      - pattern: '^alice\\+github@example\\.com$'
        priority: 20`,

    cli: `# Create a user and grant admin access
./mailaroo admin user add alice supersecret --admin

# Create a personal or shared mailbox
./mailaroo admin mailbox add alice "Projects"

# Route incoming mail with priority-ordered regexes
./mailaroo admin mailbox add-mapping <MAILBOX_ID> '^alice\\+github@example\\.com$' 20

# Authorize an explicit outbound sending address
./mailaroo admin sending-address add alice <MAILBOX_ID> alice@example.com

# Generate an AES-256-GCM encrypted DKIM key & print DNS record
./mailaroo admin dkim add example.com
./mailaroo admin dkim show-dns example.com`,
  };

  const setupCode = document.getElementById("setup-code");
  const copyBtn = document.getElementById("copy-setup-btn");
  let activeSetup = "binary";

  function renderSetup(key) {
    if (!setupCode || !SETUP_SNIPPETS[key]) return;
    activeSetup = key;
    setupCode.textContent = SETUP_SNIPPETS[key];
    document.querySelectorAll("[data-setup]").forEach((tab) => {
      tab.setAttribute("aria-selected", String(tab.dataset.setup === key));
    });
  }

  document.querySelectorAll("[data-setup]").forEach((tab) => {
    tab.addEventListener("click", () => renderSetup(tab.dataset.setup));
  });
  renderSetup(activeSetup);

  if (copyBtn) {
    copyBtn.addEventListener("click", async () => {
      const text = SETUP_SNIPPETS[activeSetup] || "";
      try {
        await navigator.clipboard.writeText(text);
        copyBtn.textContent = "COPIED ✓";
      } catch {
        copyBtn.textContent = "SELECT & COPY";
      }
      setTimeout(() => {
        copyBtn.textContent = "COPY";
      }, 1800);
    });
  }

  // Playful Live DNS Check simulation
  const recheckDnsBtn = document.getElementById("recheck-dns-btn");
  if (recheckDnsBtn) {
    recheckDnsBtn.addEventListener("click", () => {
      const badges = Array.from(document.querySelectorAll("[data-dns-badge]"));
      recheckDnsBtn.disabled = true;
      badges.forEach((b) => {
        b.textContent = "QUERYING…";
        b.classList.add("dns-status--checking");
      });
      badges.forEach((b, i) => {
        setTimeout(() => {
          b.textContent = "VERIFIED ✓";
          b.classList.remove("dns-status--checking");
          if (i === badges.length - 1) {
            recheckDnsBtn.disabled = false;
          }
        }, 320 + i * 240);
      });
    });
  }
})();
