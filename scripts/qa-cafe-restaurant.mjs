#!/usr/bin/env node

import { createHash, randomBytes, randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const projectRoot = path.resolve(scriptDir, "..");

const now = new Date();
const pad = (value) => String(value).padStart(2, "0");
const dateToken = `${now.getUTCFullYear()}${pad(now.getUTCMonth() + 1)}${pad(now.getUTCDate())}${pad(now.getUTCHours())}${pad(now.getUTCMinutes())}${pad(now.getUTCSeconds())}`;
const randomToken = randomBytes(3).toString("hex").toUpperCase();
const runId = (process.env.QA_RUN_ID || `QA-CAFE-${dateToken}-${randomToken}`).trim();
const compactRun = `${dateToken.slice(2)}${randomToken}`.slice(0, 20);
const marker = `[${runId}]`;

const config = {
  apiBaseUrl: (process.env.QA_BASE_URL || "http://localhost:8080/api/v1").replace(/\/$/, ""),
  username: process.env.QA_USERNAME || "",
  password: process.env.QA_PASSWORD || "",
  reportDir: path.resolve(projectRoot, process.env.QA_REPORT_DIR || "qa-reports"),
  requestTimeoutMs: Number(process.env.QA_REQUEST_TIMEOUT_MS || 30_000),
  closeShift: !["0", "false", "no"].includes(String(process.env.QA_CLOSE_SHIFT || "true").toLowerCase()),
};

// Skenario ini mengubah jenis usaha toko dan menambah data permanen.
const targetHost = new URL(config.apiBaseUrl).hostname;
if (!["localhost", "127.0.0.1", "[::1]"].includes(targetHost) && process.env.QA_ALLOW_REMOTE !== "yes") {
  console.error(`Ditolak: ${targetHost} bukan mesin lokal. Set QA_ALLOW_REMOTE=yes hanya untuk server uji.`);
  process.exit(2);
}
if ((process.env.APP_ENV || "").toLowerCase() === "production") {
  console.error("Ditolak: APP_ENV=production.");
  process.exit(2);
}
if (!config.username) {
  console.error("QA_USERNAME wajib diisi dengan akun pemilik toko uji.");
  process.exit(2);
}

if (!config.password) {
  console.error("QA_PASSWORD wajib diisi. Contoh PowerShell: $env:QA_PASSWORD='kata-sandi'; node scripts/qa-cafe-restaurant.mjs");
  process.exit(2);
}

const report = {
  schema_version: 1,
  run_id: runId,
  scenario: "Kafe & Restoran",
  started_at: new Date().toISOString(),
  finished_at: null,
  status: "running",
  api_base_url: config.apiBaseUrl,
  login_username: config.username,
  marker,
  steps: [],
  persisted_records: {},
  totals: { passed: 0, failed: 0 },
};

class QaFailure extends Error {
  constructor(message, details = undefined) {
    super(message);
    this.name = "QaFailure";
    this.details = details;
  }
}

const assert = (condition, message, details = undefined) => {
  if (!condition) throw new QaFailure(message, details);
};

const asArray = (value) => (Array.isArray(value) ? value : []);
const isoDate = (date) => date.toISOString().slice(0, 10);
const addDays = (date, amount) => {
  const copy = new Date(date);
  copy.setUTCDate(copy.getUTCDate() + amount);
  return copy;
};
const money = (value) => new Intl.NumberFormat("id-ID").format(value);

class ApiClient {
  constructor(baseUrl, timeoutMs) {
    this.baseUrl = baseUrl;
    this.timeoutMs = timeoutMs;
    this.accessToken = "";
  }

  async request(endpoint, options = {}) {
    const method = options.method || "GET";
    const expected = options.expected || [200];
    const url = endpoint.startsWith("http") ? endpoint : `${this.baseUrl}${endpoint}`;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), this.timeoutMs);
    const headers = new Headers(options.headers || {});
    headers.set("Accept", "application/json");
    if (this.accessToken) headers.set("Authorization", `Bearer ${this.accessToken}`);
    if (options.body !== undefined) headers.set("Content-Type", "application/json");

    let response;
    try {
      response = await fetch(url, {
        method,
        headers,
        body: options.body === undefined ? undefined : JSON.stringify(options.body),
        signal: controller.signal,
      });
    } catch (error) {
      const reason = error?.name === "AbortError" ? `permintaan melewati ${this.timeoutMs} ms` : error?.message;
      throw new QaFailure(`${method} ${url} gagal dijangkau: ${reason}`);
    } finally {
      clearTimeout(timeout);
    }

    const contentType = response.headers.get("content-type") || "";
    let payload;
    if (response.status !== 204) {
      payload = contentType.includes("json") ? await response.json() : await response.text();
    }
    if (!expected.includes(response.status)) {
      throw new QaFailure(`${method} ${endpoint} menghasilkan HTTP ${response.status}`, {
        response: payload,
        expected,
        request_id: response.headers.get("x-request-id") || "",
      });
    }
    return {
      status: response.status,
      headers: Object.fromEntries(response.headers.entries()),
      data: payload?.data,
      meta: payload?.meta,
      raw: payload,
    };
  }
}

const client = new ApiClient(config.apiBaseUrl, config.requestTimeoutMs);

async function runStep(module, name, action) {
  const started = Date.now();
  const step = { module, name, status: "running", started_at: new Date().toISOString() };
  report.steps.push(step);
  process.stdout.write(`\n[${module}] ${name} ... `);
  try {
    const result = await action();
    step.status = "passed";
    step.duration_ms = Date.now() - started;
    step.finished_at = new Date().toISOString();
    if (result !== undefined) step.result = result;
    report.totals.passed += 1;
    console.log(`LULUS (${step.duration_ms} ms)`);
    return result;
  } catch (error) {
    step.status = "failed";
    step.duration_ms = Date.now() - started;
    step.finished_at = new Date().toISOString();
    step.error = {
      name: error?.name || "Error",
      message: error?.message || String(error),
      details: error?.details,
    };
    report.totals.failed += 1;
    console.log(`GAGAL (${step.duration_ms} ms)`);
    throw error;
  }
}

async function findAll(endpoint, query = "") {
  const separator = endpoint.includes("?") ? "&" : "?";
  const items = [];
  let page = 1;
  while (page <= 50) {
    const result = await client.request(`${endpoint}${separator}page=${page}&limit=100${query}`);
    items.push(...asArray(result.data));
    if (!result.meta?.has_more) break;
    page += 1;
  }
  return items;
}

async function getOrCreateUnit(code, name, allowsFraction) {
  let units = asArray((await client.request("/units")).data);
  let unit = units.find((item) => String(item.code).toUpperCase() === code.toUpperCase());
  if (unit) return unit;
  try {
    unit = (await client.request("/units", {
      method: "POST",
      expected: [201],
      body: { code, name, allows_fraction: allowsFraction },
    })).data;
    return unit;
  } catch (error) {
    units = asArray((await client.request("/units")).data);
    unit = units.find((item) => String(item.code).toUpperCase() === code.toUpperCase());
    if (unit) return unit;
    throw error;
  }
}

async function createProduct(payload) {
  const product = (await client.request("/products", {
    method: "POST",
    expected: [201],
    body: payload,
  })).data;
  const detail = (await client.request(`/products/${product.id}`)).data;
  assert(detail?.product?.id === product.id, "Produk tidak dapat dibaca kembali setelah disimpan", { product });
  assert(asArray(detail.units).length > 0, "Produk tidak memiliki satuan jual", { product_id: product.id });
  return { product: detail.product, units: detail.units, recipe: detail.recipe };
}

function buildMarkdown(value) {
  const lines = [
    `# Laporan Pengujian Otomatis – ${value.scenario}`,
    "",
    `- **Run ID:** \`${value.run_id}\``,
    `- **Status:** ${value.status.toUpperCase()}`,
    `- **Mulai:** ${value.started_at}`,
    `- **Selesai:** ${value.finished_at || "-"}`,
    `- **Akun:** \`${value.login_username}\``,
    `- **Penanda data:** \`${value.marker}\``,
    `- **Langkah lulus:** ${value.totals.passed}`,
    `- **Langkah gagal:** ${value.totals.failed}`,
    "",
    "## Hasil per langkah",
    "",
    "| Modul | Pengujian | Status | Durasi |",
    "|---|---|---:|---:|",
  ];
  for (const step of value.steps) {
    lines.push(`| ${step.module} | ${step.name} | ${step.status === "passed" ? "LULUS" : "GAGAL"} | ${step.duration_ms ?? 0} ms |`);
    if (step.error) lines.push(`\n> **Kesalahan:** ${step.error.message}\n`);
  }
  lines.push("", "## Data yang tersimpan", "", "```json", JSON.stringify(value.persisted_records, null, 2), "```", "");
  lines.push("Semua data pengujian dibiarkan tersimpan di database dan dapat dicari menggunakan Run ID atau penanda data di atas.");
  return lines.join("\n");
}

// Akun uji tidak boleh tetap aktif setelah skenario selesai atau gagal.
async function deactivateQaUsers() {
  if (!client.accessToken) return;
  try {
    const users = await findAll("/admin/users", `&q=${encodeURIComponent(compactRun)}`);
    for (const user of users.filter((item) => item.username?.includes(compactRun.toLowerCase()))) {
      await client.request(`/admin/users/${user.id}`, {
        method: "PUT",
        body: { role_id: user.role_id, full_name: user.full_name, status: "inactive", version: user.version },
      });
    }
  } catch (error) {
    console.error(`PERINGATAN: akun uji qa_*_${compactRun} gagal dinonaktifkan, nonaktifkan manual: ${error?.message || error}`);
    process.exitCode = 1;
  }
}

async function writeReport() {
  report.finished_at = new Date().toISOString();
  await mkdir(config.reportDir, { recursive: true });
  const safeName = runId.replace(/[^A-Za-z0-9._-]/g, "_");
  const jsonPath = path.join(config.reportDir, `${safeName}.json`);
  const mdPath = path.join(config.reportDir, `${safeName}.md`);
  await writeFile(jsonPath, `${JSON.stringify(report, null, 2)}\n`, "utf8");
  await writeFile(mdPath, `${buildMarkdown(report)}\n`, "utf8");
  console.log(`\nLaporan JSON : ${jsonPath}`);
  console.log(`Laporan Markdown: ${mdPath}`);
}

let createdShift = null;
let expectedCashAtClose = 0;

try {
  const origin = new URL(config.apiBaseUrl).origin;
  await runStep("Fondasi", "Health check API dan database", async () => {
    const result = await client.request(`${origin}/health/ready`, { expected: [200] });
    assert(result.data?.status === "ready", "API hidup tetapi database belum siap", result.data);
    return result.data;
  });

  const login = await runStep("Administrasi", "Login pemilik dengan perangkat pengujian terpisah", async () => {
    const fingerprint = createHash("sha256").update(runId).digest("hex");
    const response = await client.request("/auth/login", {
      method: "POST",
      expected: [200],
      body: {
        username: config.username,
        password: config.password,
        device_code: `QA-${compactRun}`.slice(0, 64),
        device_name: `Pengujian Otomatis Kafe ${compactRun}`.slice(0, 120),
        device_fingerprint: fingerprint,
      },
    });
    assert(response.data?.access_token, "Login tidak menghasilkan access token");
    client.accessToken = response.data.access_token;
    assert(response.data?.user?.username === config.username, "Akun login berbeda dari akun yang diminta", response.data?.user);
    assert(response.data?.user?.role === "owner", "Pengujian wajib dijalankan menggunakan akun pemilik", response.data?.user);
    report.persisted_records.login_device = {
      device_code: `QA-${compactRun}`.slice(0, 64),
      user_id: response.data.user.id,
      store_id: response.data.user.store_id,
    };
    return { user_id: response.data.user.id, role: response.data.user.role, store_id: response.data.user.store_id };
  });

  await runStep("Administrasi", "Verifikasi sesi dan ubah jenis usaha menjadi Kafe & Restoran", async () => {
    const me = (await client.request("/me")).data;
    assert(me?.username === config.username, "Endpoint /me tidak mengembalikan pengguna login", me);
    const store = (await client.request("/admin/store")).data;
    assert(store?.id === login.store_id, "Toko aktif tidak sesuai dengan toko akun", { store, login });
    const updated = (await client.request("/admin/store", {
      method: "PUT",
      body: {
        name: store.name,
        business_type: "cafe_restaurant",
        address: store.address || "",
        phone: store.phone || "",
        timezone: store.timezone || "Asia/Jakarta",
        receipt_footer: store.receipt_footer || "",
        allow_negative_stock: Boolean(store.allow_negative_stock),
        require_debt_approval: Boolean(store.require_debt_approval),
        discount_approval_threshold_bps: Number(store.discount_approval_threshold_bps || 0),
        debt_approval_threshold: Number(store.debt_approval_threshold || 0),
        version: Number(store.version),
      },
    })).data;
    assert(updated?.business_type === "cafe_restaurant", "Jenis usaha gagal disimpan sebagai Kafe & Restoran", updated);
    report.persisted_records.store = { id: updated.id, name: updated.name, business_type: updated.business_type };
    return report.persisted_records.store;
  });

  await runStep("Administrasi", "Tolak upaya pemilik menonaktifkan akun sendiri", async () => {
    const users = await findAll("/admin/users", `&q=${encodeURIComponent(config.username)}`);
    const owner = users.find((item) => item.id === login.user_id);
    assert(owner?.role_id && owner?.version, "Data akun pemilik tidak tersedia untuk pengujian proteksi", owner);
    const rejected = await client.request(`/admin/users/${owner.id}`, {
      method: "PUT",
      expected: [409],
      body: { role_id: owner.role_id, full_name: owner.full_name, status: "inactive", version: owner.version },
    });
    assert(rejected.raw?.error?.code === "cannot_disable_self", "Backend tidak menolak penonaktifan akun sendiri dengan kode yang tepat", rejected.raw);
    const reread = (await client.request("/me")).data;
    assert(reread?.id === owner.id, "Akun pemilik berubah setelah permintaan terlarang", reread);
    return { rejected_code: rejected.raw.error.code };
  });

  const roles = await runStep("Administrasi", "Ambil hak akses dan temukan peran kasir", async () => {
    const values = asArray((await client.request("/admin/roles")).data);
    const cashier = values.find((item) => item.code === "cashier");
    assert(cashier?.id, "Hak akses Kasir tidak tersedia pada toko", values);
    return { cashier };
  });

  const accounts = await runStep("Administrasi", "Buat akun kasir dan akun barista sebelum data karyawan", async () => {
    // Acak per akun dan per jalan; tidak dapat diturunkan dari username.
    const password = `Qa!1a${randomBytes(18).toString("base64url")}`;
    const definitions = [
      { key: "cashier", username: `qa_kasir_${compactRun}`.toLowerCase(), full_name: `QA Kasir ${compactRun}` },
      { key: "barista", username: `qa_barista_${compactRun}`.toLowerCase(), full_name: `QA Barista ${compactRun}` },
    ];
    const created = {};
    for (const item of definitions) {
      const value = (await client.request("/admin/users", {
        method: "POST",
        expected: [201],
        body: { role_id: roles.cashier.id, username: item.username, full_name: item.full_name, password },
      })).data;
      assert(value?.id, `Akun ${item.key} tidak memiliki ID`, value);
      assert(value?.role === "cashier", `Akun ${item.key} tidak menggunakan hak akses kasir`, value);
      created[item.key] = value;
    }
    const users = await findAll("/admin/users", `&q=${encodeURIComponent(compactRun)}`);
    assert(users.some((item) => item.id === created.cashier.id), "Akun kasir tidak ditemukan saat dibaca ulang");
    assert(users.some((item) => item.id === created.barista.id), "Akun barista tidak ditemukan saat dibaca ulang");
    report.persisted_records.users = Object.fromEntries(Object.entries(created).map(([key, value]) => [key, { id: value.id, username: value.username, role: value.role }]));
    return report.persisted_records.users;
  });

  const employees = await runStep("Karyawan & Gaji", "Hubungkan akun ke karyawan dan validasi kode otomatis", async () => {
    const today = isoDate(now);
    const ownerRejected = await client.request("/employees", {
      method: "POST",
      expected: [409],
      body: {
        user_id: login.user_id,
        position: "Pemilik",
        phone: "",
        hire_date: today,
        salary_type: "monthly",
        salary_rate: 1,
        monthly_salary: 1,
        status: "active",
      },
    });
    assert(ownerRejected.raw?.error?.code === "owner_account_not_allowed", "Akun pemilik masih dapat dijadikan karyawan", ownerRejected.raw);
    const cashier = (await client.request("/employees", {
      method: "POST",
      expected: [201],
      body: {
        user_id: accounts.cashier.id,
        position: "Kasir Kafe",
        phone: "081200000001",
        hire_date: today,
        salary_type: "daily",
        salary_rate: 120000,
        monthly_salary: 0,
        status: "active",
      },
    })).data;
    const barista = (await client.request("/employees", {
      method: "POST",
      expected: [201],
      body: {
        user_id: accounts.barista.id,
        position: "Barista",
        phone: "081200000002",
        hire_date: today,
        salary_type: "hourly",
        salary_rate: 25000,
        monthly_salary: 0,
        status: "active",
      },
    })).data;
    assert(/^KK\d+$/.test(cashier.employee_code), "Kode karyawan kasir tidak dibuat otomatis", cashier);
    assert(/^KK\d+$/.test(barista.employee_code), "Kode karyawan barista tidak dibuat otomatis", barista);
    assert(cashier.employee_code !== barista.employee_code, "Kode otomatis karyawan terduplikasi", { cashier, barista });
    assert(cashier.user_id === accounts.cashier.id, "Akun kasir tidak terhubung dengan karyawan kasir", cashier);
    assert(barista.user_id === accounts.barista.id, "Akun barista tidak terhubung dengan karyawan barista", barista);
    const duplicateLink = await client.request("/employees", {
      method: "POST",
      expected: [409],
      body: {
        user_id: accounts.cashier.id,
        position: "Kasir Duplikat",
        phone: "",
        hire_date: today,
        salary_type: "daily",
        salary_rate: 120000,
        monthly_salary: 0,
        status: "active",
      },
    });
    assert(duplicateLink.raw?.error?.code === "user_already_linked", "Satu akun masih dapat terhubung ke dua karyawan", duplicateLink.raw);
    report.persisted_records.employees = {
      cashier: { id: cashier.id, code: cashier.employee_code, user_id: cashier.user_id, salary_type: cashier.salary_type },
      barista: { id: barista.id, code: barista.employee_code, user_id: barista.user_id, salary_type: barista.salary_type },
    };
    return report.persisted_records.employees;
  });

  createdShift = await runStep("Sif & Kas", "Buka sif khusus perangkat pengujian", async () => {
    const openingAmount = 500000;
    const shift = (await client.request("/shifts", {
      method: "POST",
      expected: [201],
      body: { opening_amount: openingAmount },
    })).data;
    assert(shift?.status === "open", "Sif tidak berstatus terbuka", shift);
    const current = (await client.request("/shifts/current")).data;
    assert(current?.id === shift.id, "Sif aktif tidak dapat dibaca kembali", { shift, current });
    const duplicate = await client.request("/shifts", {
      method: "POST",
      expected: [409],
      body: { opening_amount: openingAmount },
    });
    assert(duplicate.raw?.error?.code === "shift_already_open", "Perangkat masih dapat membuka dua sif aktif", duplicate.raw);
    expectedCashAtClose = openingAmount;
    report.persisted_records.shift = { id: shift.id, opening_amount: openingAmount, status: shift.status };
    return shift;
  });

  await runStep("Sif & Kas", "Catat modal masuk dan biaya operasional kasir", async () => {
    const capital = (await client.request("/cash-movements", {
      method: "POST",
      expected: [201],
      body: {
        shift_id: createdShift.id,
        movement_type: "capital",
        fund_source: "cashier",
        direction: "in",
        amount: 100000,
        category: "Modal pengujian",
        notes: `${marker} Modal kas skenario kafe`,
      },
    })).data;
    const expense = (await client.request("/cash-movements", {
      method: "POST",
      expected: [201],
      body: {
        shift_id: createdShift.id,
        movement_type: "expense",
        fund_source: "cashier",
        direction: "out",
        amount: 25000,
        category: "Kebersihan",
        notes: `${marker} Pembelian cairan pembersih`,
      },
    })).data;
    expectedCashAtClose += 100000 - 25000;
    report.persisted_records.cash_movements = [capital.id, expense.id];
    return { capital_id: capital.id, expense_id: expense.id };
  });

  await runStep("Karyawan & Gaji", "Bayar gaji harian dan gaji per jam", async () => {
    const today = isoDate(now);
    const yesterday = isoDate(addDays(now, -1));
    const daily = (await client.request(`/employees/${employees.cashier.id}/salaries`, {
      method: "POST",
      expected: [201],
      body: {
        period_start: yesterday,
        period_end: today,
        salary_type: "daily",
        unit_rate: 120000,
        work_quantity_milli: 2000,
        base_salary: 0,
        bonus: 10000,
        deductions: 0,
        paid_on: today,
        payment_method: "transfer",
        notes: `${marker} Gaji harian kasir dua hari`,
      },
    })).data;
    const duplicateDaily = await client.request(`/employees/${employees.cashier.id}/salaries`, {
      method: "POST",
      expected: [409],
      body: {
        period_start: yesterday,
        period_end: today,
        salary_type: "daily",
        unit_rate: 120000,
        work_quantity_milli: 2000,
        base_salary: 0,
        bonus: 10000,
        deductions: 0,
        paid_on: today,
        payment_method: "transfer",
        notes: `${marker} Duplikasi gaji harus ditolak`,
      },
    });
    assert(duplicateDaily.raw?.error?.code === "salary_period_exists", "Periode gaji duplikat tidak ditolak", duplicateDaily.raw);
    const hourly = (await client.request(`/employees/${employees.barista.id}/salaries`, {
      method: "POST",
      expected: [201],
      body: {
        period_start: today,
        period_end: today,
        salary_type: "hourly",
        unit_rate: 25000,
        work_quantity_milli: 8000,
        base_salary: 0,
        bonus: 0,
        deductions: 5000,
        paid_on: today,
        payment_method: "cash",
        shift_id: createdShift.id,
        notes: `${marker} Gaji barista delapan jam`,
      },
    })).data;
    assert(daily.base_salary === 240000 && daily.net_salary === 250000, "Perhitungan gaji harian tidak sesuai", daily);
    assert(hourly.base_salary === 200000 && hourly.net_salary === 195000, "Perhitungan gaji per jam tidak sesuai", hourly);
    expectedCashAtClose -= hourly.net_salary;
    const dailyHistory = asArray((await client.request(`/employees/${employees.cashier.id}/salaries`)).data);
    const hourlyHistory = asArray((await client.request(`/employees/${employees.barista.id}/salaries`)).data);
    assert(dailyHistory.some((item) => item.id === daily.id), "Gaji harian tidak tersimpan dalam riwayat");
    assert(hourlyHistory.some((item) => item.id === hourly.id), "Gaji per jam tidak tersimpan dalam riwayat");
    report.persisted_records.salary_payments = {
      daily: { id: daily.id, net_salary: daily.net_salary },
      hourly: { id: hourly.id, net_salary: hourly.net_salary },
    };
    return report.persisted_records.salary_payments;
  });

  const supplier = await runStep("Pembelian & Pemasok", "Buat pemasok bahan baku kafe", async () => {
    const value = (await client.request("/suppliers", {
      method: "POST",
      expected: [201],
      body: {
        code: `SUP-${compactRun}`.slice(0, 32),
        name: `QA Pemasok Kopi ${compactRun}`,
        phone: "081300000001",
        address: `${marker} Gudang bahan baku`,
        status: "active",
        version: 0,
      },
    })).data;
    const values = await findAll("/suppliers", `&q=${encodeURIComponent(compactRun)}`);
    assert(values.some((item) => item.id === value.id), "Pemasok tidak ditemukan setelah disimpan", values);
    report.persisted_records.supplier = { id: value.id, code: value.code, name: value.name };
    return value;
  });

  const catalog = await runStep("Produk", "Buat kategori, satuan, bahan baku, dan menu resep", async () => {
    const category = (await client.request("/categories", {
      method: "POST",
      expected: [201],
      body: { name: `QA Menu Kafe ${compactRun}` },
    })).data;
    const [gram, ml, cup] = await Promise.all([
      getOrCreateUnit("GR", "Gram", true),
      getOrCreateUnit("ML", "Mililiter", true),
      getOrCreateUnit("CUP", "Cup", false),
    ]);
    const coffee = await createProduct({
      category_id: category.id,
      primary_supplier_id: supplier.id,
      base_unit_id: gram.id,
      sku: `QA-COF-${compactRun}`.slice(0, 64),
      barcode: null,
      name: `QA Biji Kopi ${compactRun}`,
      brand: "QA Roastery",
      product_kind: "ingredient",
      metadata: { test_run: runId, ingredient: "coffee" },
      minimum_stock_milli: 100000,
      track_batch: false,
      initial_unit: {
        unit_id: gram.id,
        barcode: null,
        conversion_factor_milli: 1000,
        sale_price: 0,
        sale_price_general: 0,
        sale_price_reseller: 0,
        sale_price_agent: 0,
        purchase_price: 150,
        is_default_sale: false,
      },
    });
    const milk = await createProduct({
      category_id: category.id,
      primary_supplier_id: supplier.id,
      base_unit_id: ml.id,
      sku: `QA-MLK-${compactRun}`.slice(0, 64),
      barcode: null,
      name: `QA Susu Cair ${compactRun}`,
      brand: "QA Dairy",
      product_kind: "ingredient",
      metadata: { test_run: runId, ingredient: "milk" },
      minimum_stock_milli: 1000000,
      track_batch: false,
      initial_unit: {
        unit_id: ml.id,
        barcode: null,
        conversion_factor_milli: 1000,
        sale_price: 0,
        sale_price_general: 0,
        sale_price_reseller: 0,
        sale_price_agent: 0,
        purchase_price: 20,
        is_default_sale: false,
      },
    });
    const menu = await createProduct({
      category_id: category.id,
      primary_supplier_id: null,
      base_unit_id: cup.id,
      sku: `QA-MNU-${compactRun}`.slice(0, 64),
      barcode: null,
      name: `QA Kopi Susu ${compactRun}`,
      brand: "QA Cafe",
      product_kind: "menu",
      metadata: { test_run: runId, menu: "kopi_susu" },
      minimum_stock_milli: 0,
      track_batch: false,
      initial_unit: {
        unit_id: cup.id,
        barcode: null,
        conversion_factor_milli: 1000,
        sale_price: 25000,
        sale_price_general: 25000,
        sale_price_reseller: 24000,
        sale_price_agent: 23000,
        purchase_price: 0,
        is_default_sale: true,
      },
      recipe: {
        yield_quantity_milli: 1000,
        items: [
          { ingredient_product_id: coffee.product.id, quantity_milli: 18000 },
          { ingredient_product_id: milk.product.id, quantity_milli: 150000 },
        ],
      },
    });
    const recipe = (await client.request(`/products/${menu.product.id}/recipe`)).data;
    assert(asArray(recipe?.items).length === 2, "Resep menu tidak menyimpan dua bahan", recipe);
    const invalidMenu = await client.request("/products", {
      method: "POST",
      expected: [422],
      body: {
        category_id: category.id,
        primary_supplier_id: null,
        base_unit_id: cup.id,
        sku: `QA-BAD-${compactRun}`.slice(0, 64),
        barcode: null,
        name: `QA Menu Tanpa Resep ${compactRun}`,
        brand: "QA Cafe",
        product_kind: "menu",
        metadata: { test_run: runId, invalid_case: true },
        minimum_stock_milli: 0,
        track_batch: false,
        initial_unit: {
          unit_id: cup.id,
          barcode: null,
          conversion_factor_milli: 1000,
          sale_price: 10000,
          sale_price_general: 10000,
          sale_price_reseller: 10000,
          sale_price_agent: 10000,
          purchase_price: 0,
          is_default_sale: true,
        },
      },
    });
    assert(invalidMenu.raw?.error?.code === "recipe_required", "Produk menu tanpa resep tidak ditolak", invalidMenu.raw);
    report.persisted_records.catalog = {
      category_id: category.id,
      units: { gram: gram.id, ml: ml.id, cup: cup.id },
      products: {
        coffee: { id: coffee.product.id, unit_id: coffee.units[0].id, sku: coffee.product.sku },
        milk: { id: milk.product.id, unit_id: milk.units[0].id, sku: milk.product.sku },
        menu: { id: menu.product.id, unit_id: menu.units[0].id, sku: menu.product.sku },
      },
    };
    return { category, coffee, milk, menu };
  });

  await runStep("Persediaan", "Catat stok awal bahan baku melalui penyesuaian", async () => {
    const movement = (await client.request("/inventory/adjustments", {
      method: "POST",
      expected: [201],
      body: {
        id: randomUUID(),
        product_id: catalog.coffee.product.id,
        product_unit_id: catalog.coffee.units[0].id,
        movement_type: "opening",
        quantity_milli: 100000,
        reason: `${marker} Stok awal 100 gram untuk pengujian`,
        occurred_at: new Date().toISOString(),
        batch_number: "",
        expires_on: null,
      },
    })).data;
    assert(movement?.balance_after_milli === 100000, "Saldo stok awal tidak sesuai", movement);
    report.persisted_records.inventory_opening_movement = movement.id;
    return { movement_id: movement.id, balance: movement.balance_after_milli };
  });

  const purchase = await runStep("Pembelian & Pemasok", "Buat pembelian dengan pembayaran sebagian dan terima barang", async () => {
    const dueDate = isoDate(addDays(now, 14));
    const created = (await client.request("/purchases", {
      method: "POST",
      expected: [201],
      body: {
        supplier_id: supplier.id,
        invoice_number: `INV-${compactRun}`.slice(0, 128),
        items: [
          {
            product_unit_id: catalog.coffee.units[0].id,
            quantity_milli: 1000000,
            unit_cost: 150,
            discount: 0,
            batch_number: "",
            expires_on: null,
          },
          {
            product_unit_id: catalog.milk.units[0].id,
            quantity_milli: 10000000,
            unit_cost: 20,
            discount: 0,
            batch_number: "",
            expires_on: null,
          },
        ],
        discount: 0,
        additional_cost: 0,
        paid_amount: 100000,
        payment_method: "transfer",
        payment_reference: `${marker} DP pembelian`,
        due_date: `${dueDate}T00:00:00.000Z`,
        purchased_at: new Date().toISOString(),
      },
    })).data;
    assert(created.total === 350000, "Total pembelian bahan baku tidak sesuai", created);
    assert(created.paid_amount === 100000, "Pembayaran awal pembelian tidak sesuai", created);
    const detail = (await client.request(`/purchases/${created.id}`)).data;
    assert(asArray(detail?.items).length === 2, "Detail pembelian tidak menyimpan dua barang", detail);
    const received = (await client.request(`/purchases/${created.id}/receive`, {
      method: "POST",
      body: {
        items: detail.items.map((item) => ({ purchase_item_id: item.id, quantity_milli: item.quantity_milli })),
        due_date: `${dueDate}T00:00:00.000Z`,
        notes: `${marker} Seluruh bahan diterima dalam kondisi baik`,
      },
    })).data;
    assert(["received", "partially_received"].includes(received.status), "Status penerimaan pembelian tidak valid", received);
    const reread = (await client.request(`/purchases/${created.id}`)).data;
    assert(reread.purchase?.received_quantity_milli === reread.purchase?.ordered_quantity_milli, "Jumlah diterima tidak sama dengan jumlah dipesan", reread.purchase);
    report.persisted_records.purchase = {
      id: created.id,
      number: created.number,
      total: created.total,
      paid_amount: created.paid_amount,
      status: reread.purchase.status,
    };
    return reread;
  });

  const balancesBeforeSale = await runStep("Persediaan", "Verifikasi saldo, kartu stok, dan stok opname", async () => {
    const values = await findAll("/inventory/balances", `&q=${encodeURIComponent(compactRun)}`);
    const coffee = values.find((item) => item.product_id === catalog.coffee.product.id);
    const milk = values.find((item) => item.product_id === catalog.milk.product.id);
    assert(coffee?.quantity_milli === 1100000, "Saldo kopi setelah stok awal dan pembelian tidak sesuai", coffee);
    assert(milk?.quantity_milli === 10000000, "Saldo susu setelah pembelian tidak sesuai", milk);
    const card = await findAll(`/inventory/products/${catalog.coffee.product.id}/card`);
    assert(card.some((item) => item.movement_type === "opening"), "Kartu stok tidak memuat stok awal", card);
    assert(card.some((item) => item.movement_type === "purchase"), "Kartu stok tidak memuat penerimaan pembelian", card);
    const opname = (await client.request("/inventory/opnames", {
      method: "POST",
      expected: [201],
      body: {
        notes: `${marker} Stok opname otomatis tanpa selisih`,
        items: [{ product_id: coffee.product_id, physical_quantity_milli: coffee.quantity_milli }],
      },
    })).data;
    const confirmed = (await client.request(`/inventory/opnames/${opname.id}/confirm`, { method: "POST" })).data;
    assert(confirmed?.status === "confirmed", "Stok opname gagal dikonfirmasi", confirmed);
    report.persisted_records.stock_opname = { id: opname.id, status: confirmed.status };
    return { coffee, milk };
  });

  const customer = await runStep("Pelanggan & Piutang", "Buat pelanggan dengan batas kredit", async () => {
    const value = (await client.request("/customers", {
      method: "POST",
      expected: [201],
      body: {
        code: `CUST-${compactRun}`.slice(0, 32),
        name: `QA Pelanggan Kafe ${compactRun}`,
        phone: "081400000001",
        address: `${marker} Pelanggan pengujian`,
        credit_limit: 1000000,
        blocked: false,
        status: "active",
        version: 0,
      },
    })).data;
    const values = await findAll("/customers", `&q=${encodeURIComponent(compactRun)}`);
    assert(values.some((item) => item.id === value.id), "Pelanggan tidak ditemukan setelah disimpan", values);
    report.persisted_records.customer = { id: value.id, code: value.code, name: value.name };
    return value;
  });

  const sale = await runStep("Kasir", "Jual menu dengan pembayaran tunai dan piutang secara idempoten", async () => {
    const saleId = randomUUID();
    const body = {
      id: saleId,
      device_sequence: 1,
      customer_id: customer.id,
      shift_id: createdShift.id,
      items: [{ product_unit_id: catalog.menu.units[0].id, quantity_milli: 1000, discount: 0, price_tier: "general" }],
      payments: [
        { method: "cash", amount: 10000, reference: `${marker} Tunai`, tendered_amount: 10000, change_amount: 0 },
        { method: "debt", amount: 15000, reference: `${marker} Piutang pelanggan`, tendered_amount: 15000, change_amount: 0 },
      ],
      transaction_discount: 0,
      rounding: 0,
      notes: `${marker} Penjualan satu cup kopi susu`,
      due_date: addDays(now, 7).toISOString(),
      business_at: new Date().toISOString(),
    };
    const first = await client.request("/sales", {
      method: "POST",
      expected: [201],
      headers: { "Idempotency-Key": saleId },
      body,
    });
    assert(first.data?.sale?.id === saleId, "Transaksi kasir tidak tersimpan menggunakan ID yang dikirim", first.data);
    assert(first.data?.sale?.total === 25000, "Total transaksi kasir tidak sesuai", first.data?.sale);
    const replay = await client.request("/sales", {
      method: "POST",
      expected: [201],
      headers: { "Idempotency-Key": saleId },
      body,
    });
    assert(replay.data?.sale?.id === saleId, "Pemutaran ulang idempoten menghasilkan transaksi berbeda", replay.data);
    assert(replay.headers["idempotent-replayed"] === "true", "Backend tidak menandai replay idempoten", replay.headers);
    const detail = (await client.request(`/sales/${saleId}`)).data;
    const receipt = (await client.request(`/sales/${saleId}/receipt`)).data;
    assert(detail?.sale?.id === saleId && receipt, "Transaksi atau struk tidak dapat dibaca ulang", { detail, receipt });
    expectedCashAtClose += 10000;
    report.persisted_records.sale = { id: saleId, number: first.data.sale.number, total: first.data.sale.total, status: first.data.sale.status };
    return first.data;
  });

  await runStep("Persediaan", "Pastikan penjualan menu mengurangi stok bahan sesuai resep", async () => {
    const values = await findAll("/inventory/balances", `&q=${encodeURIComponent(compactRun)}`);
    const coffee = values.find((item) => item.product_id === catalog.coffee.product.id);
    const milk = values.find((item) => item.product_id === catalog.milk.product.id);
    assert(coffee?.quantity_milli === balancesBeforeSale.coffee.quantity_milli - 18000, "Stok kopi tidak berkurang 18 gram", { before: balancesBeforeSale.coffee, after: coffee });
    assert(milk?.quantity_milli === balancesBeforeSale.milk.quantity_milli - 150000, "Stok susu tidak berkurang 150 ml", { before: balancesBeforeSale.milk, after: milk });
    report.persisted_records.inventory_final = {
      coffee_quantity_milli: coffee.quantity_milli,
      milk_quantity_milli: milk.quantity_milli,
    };
    return report.persisted_records.inventory_final;
  });

  await runStep("Pelanggan & Piutang", "Verifikasi piutang pelanggan, pengingat, dan cicilan", async () => {
    let values = await findAll("/receivables?status=open");
    let debt = values.find((item) => item.sale_id === sale.sale.id);
    assert(debt?.original_amount === 15000 && debt?.balance === 15000, "Piutang pelanggan dari transaksi tidak sesuai", debt);
    const reminder = (await client.request(`/receivables/${debt.id}/reminder`)).data;
    assert(reminder, "Pesan pengingat piutang tidak tersedia");
    const excess = await client.request(`/receivables/${debt.id}/payments`, {
      method: "POST",
      expected: [409],
      body: { amount: 15001, method: "transfer", reference: `${marker} Pembayaran berlebih harus ditolak`, shift_id: null },
    });
    assert(excess.raw?.error?.code === "excess_payment", "Pembayaran piutang melebihi saldo tidak ditolak", excess.raw);
    const paymentReference = `${marker} Cicilan pelanggan`;
    const paymentResult = (await client.request(`/receivables/${debt.id}/payments`, {
      method: "POST",
      expected: [201],
      body: { amount: 5000, method: "transfer", reference: paymentReference, shift_id: null },
    })).data;
    assert(paymentResult?.id === debt.id && paymentResult?.paid_amount === 5000, "Endpoint pembayaran tidak mengembalikan saldo piutang yang diperbarui", paymentResult);
    values = await findAll("/receivables?status=open");
    debt = values.find((item) => item.id === debt.id);
    assert(debt?.balance === 10000 && debt?.paid_amount === 5000, "Saldo piutang setelah cicilan tidak sesuai", debt);
    report.persisted_records.customer_receivable = { id: debt.id, original_amount: 15000, paid_amount: 5000, balance: 10000, payment_reference: paymentReference };
    return report.persisted_records.customer_receivable;
  });

  await runStep("Hutang & Piutang", "Cicil hutang otomatis dari pembelian", async () => {
    let values = await findAll("/payables?status=open", `&q=${encodeURIComponent(compactRun)}`);
    let debt = values.find((item) => item.purchase_id === purchase.purchase.id);
    assert(debt?.original_amount === 250000 && debt?.balance === 250000, "Hutang pembelian tidak sebesar sisa pembayaran", debt);
    const excess = await client.request(`/payables/${debt.id}/payments`, {
      method: "POST",
      expected: [409],
      body: { amount: 250001, method: "transfer", reference: `${marker} Pembayaran berlebih harus ditolak`, shift_id: null },
    });
    assert(excess.raw?.error?.code === "invalid_payment", "Pembayaran hutang melebihi saldo tidak ditolak", excess.raw);
    await client.request(`/payables/${debt.id}/payments`, {
      method: "POST",
      expected: [201],
      body: { amount: 50000, method: "transfer", reference: `${marker} Cicilan pembelian`, shift_id: null },
    });
    const history = asArray((await client.request(`/payables/${debt.id}/payments`)).data);
    assert(history.some((item) => item.amount === 50000), "Riwayat cicilan hutang pembelian tidak tersimpan", history);
    values = await findAll("/payables?status=open", `&q=${encodeURIComponent(compactRun)}`);
    debt = values.find((item) => item.id === debt.id);
    assert(debt?.balance === 200000 && debt?.paid_amount === 50000, "Saldo hutang pembelian setelah cicilan tidak sesuai", debt);
    const purchaseAfterPayment = (await client.request(`/purchases/${purchase.purchase.id}`)).data;
    assert(purchaseAfterPayment?.purchase?.paid_amount === 150000, "Cicilan hutang tidak memperbarui nilai dibayar pada pembelian", purchaseAfterPayment?.purchase);
    report.persisted_records.purchase.paid_amount_after_debt_payment = purchaseAfterPayment.purchase.paid_amount;
    report.persisted_records.purchase_payable = { id: debt.id, original_amount: 250000, paid_amount: 50000, balance: 200000 };
    return debt;
  });

  await runStep("Hutang & Piutang", "Catat hutang pemasok manual dan bayar sebagian", async () => {
    const created = (await client.request("/payables", {
      method: "POST",
      expected: [201],
      body: {
        supplier_id: supplier.id,
        amount: 125000,
        due_date: isoDate(addDays(now, 21)),
        reference_number: `HUT-${compactRun}`.slice(0, 128),
        description: `${marker} Saldo awal hutang bahan kemasan`,
      },
    })).data;
    assert(created?.source === "manual" && created?.balance === 125000, "Hutang manual tidak tersimpan dengan benar", created);
    await client.request(`/payables/${created.id}/payments`, {
      method: "POST",
      expected: [201],
      body: { amount: 25000, method: "transfer", reference: `${marker} Cicilan hutang manual`, shift_id: null },
    });
    const values = await findAll("/payables?status=open", `&q=${encodeURIComponent(compactRun)}`);
    const reread = values.find((item) => item.id === created.id);
    assert(reread?.balance === 100000 && reread?.paid_amount === 25000, "Saldo hutang manual setelah cicilan tidak sesuai", reread);
    const history = asArray((await client.request(`/payables/${created.id}/payments`)).data);
    assert(history.length >= 1, "Riwayat pembayaran hutang manual kosong");
    report.persisted_records.manual_payable = { id: created.id, original_amount: 125000, paid_amount: 25000, balance: 100000 };
    return reread;
  });

  await runStep("Hutang & Piutang", "Catat piutang kepada pemasok manual dan terima cicilan", async () => {
    const created = (await client.request("/supplier-receivables", {
      method: "POST",
      expected: [201],
      body: {
        supplier_id: supplier.id,
        amount: 80000,
        due_date: isoDate(addDays(now, 10)),
        reference_number: `PIU-${compactRun}`.slice(0, 128),
        description: `${marker} Kelebihan pembayaran yang harus dikembalikan pemasok`,
      },
    })).data;
    assert(created?.balance === 80000, "Piutang pemasok manual tidak tersimpan dengan benar", created);
    await client.request(`/supplier-receivables/${created.id}/payments`, {
      method: "POST",
      expected: [201],
      body: { amount: 30000, method: "transfer", reference: `${marker} Pengembalian sebagian pemasok`, shift_id: null },
    });
    const values = await findAll("/supplier-receivables?status=open", `&q=${encodeURIComponent(compactRun)}`);
    const reread = values.find((item) => item.id === created.id);
    assert(reread?.balance === 50000 && reread?.paid_amount === 30000, "Saldo piutang pemasok setelah cicilan tidak sesuai", reread);
    const history = asArray((await client.request(`/supplier-receivables/${created.id}/payments`)).data);
    assert(history.some((item) => item.amount === 30000), "Riwayat cicilan piutang pemasok tidak tersimpan", history);
    const summary = (await client.request("/supplier-debts/summary")).data;
    assert(summary, "Ringkasan hutang dan piutang pemasok tidak tersedia");
    report.persisted_records.supplier_receivable = { id: created.id, original_amount: 80000, paid_amount: 30000, balance: 50000 };
    return { receivable: reread, summary };
  });

  await runStep("Administrasi", "Verifikasi riwayat aktivitas tersimpan", async () => {
    const from = encodeURIComponent(addDays(now, -1).toISOString());
    const to = encodeURIComponent(addDays(now, 1).toISOString());
    const values = await findAll(`/admin/audit-logs?from=${from}&to=${to}`);
    const actions = new Set(values.map((item) => item.action));
    const required = ["user.create", "employee.create", "sale.create", "purchase.create", "inventory.adjust"];
    const missing = required.filter((action) => !actions.has(action));
    assert(missing.length === 0, "Beberapa aktivitas penting tidak tercatat pada audit log", { missing, actions: [...actions] });
    return { total_logs_loaded: values.length, required_actions: required };
  });

  if (config.closeShift) {
    await runStep("Sif & Kas", "Tutup sif dan cocokkan kas tanpa selisih", async () => {
      const closed = (await client.request(`/shifts/${createdShift.id}/close`, {
        method: "POST",
        body: { actual_amount: expectedCashAtClose, notes: `${marker} Penutupan otomatis` },
      })).data;
      assert(closed?.status === "closed", "Sif tidak berhasil ditutup", closed);
      assert(closed?.expected_amount === expectedCashAtClose, "Kas yang diharapkan berbeda dari kalkulasi skenario", { expectedCashAtClose, closed });
      assert(closed?.difference_amount === 0, "Penutupan sif menghasilkan selisih kas", closed);
      report.persisted_records.shift = { ...report.persisted_records.shift, status: closed.status, expected_amount: closed.expected_amount, actual_amount: closed.actual_amount, difference_amount: closed.difference_amount };
      return report.persisted_records.shift;
    });
  }

  await runStep("Verifikasi Persistensi API", "Baca ulang seluruh data utama tanpa menghapus data uji", async () => {
    const [users, employeesList, products, suppliers, customers, sales, purchases, payables, supplierReceivables] = await Promise.all([
      findAll("/admin/users", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/employees", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/products", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/suppliers", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/customers", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/sales", `&q=${encodeURIComponent(report.persisted_records.sale.number)}`),
      findAll("/purchases"),
      findAll("/payables", `&q=${encodeURIComponent(compactRun)}`),
      findAll("/supplier-receivables", `&q=${encodeURIComponent(compactRun)}`),
    ]);
    const checks = {
      users: users.length >= 2,
      employees: employeesList.length >= 2,
      products: products.length >= 3,
      suppliers: suppliers.some((item) => item.id === supplier.id),
      customers: customers.some((item) => item.id === customer.id),
      sales: sales.some((item) => item.id === report.persisted_records.sale.id),
      purchases: purchases.some((item) => item.id === report.persisted_records.purchase.id),
      payables: payables.length >= 2,
      supplier_receivables: supplierReceivables.length >= 1,
    };
    const failed = Object.entries(checks).filter(([, passed]) => !passed).map(([key]) => key);
    assert(failed.length === 0, "Data pengujian tidak lengkap saat dibaca ulang melalui API", { failed, checks });
    return checks;
  });

  report.status = "passed";
  console.log(`\n\nPENGUJIAN LULUS: ${report.totals.passed} langkah.`);
  console.log(`Data tetap tersimpan di database dengan penanda ${marker}.`);
} catch (error) {
  report.status = "failed";
  report.failure = { name: error?.name || "Error", message: error?.message || String(error), details: error?.details };
  console.error(`\n\nPENGUJIAN GAGAL: ${report.failure.message}`);
  if (report.failure.details) console.error(JSON.stringify(report.failure.details, null, 2));
  process.exitCode = 1;
} finally {
  await deactivateQaUsers();
  await writeReport();
  console.log(`Ringkasan: ${report.totals.passed} lulus, ${report.totals.failed} gagal.`);
  if (report.persisted_records.sale) console.log(`Transaksi uji: ${report.persisted_records.sale.number} (${money(report.persisted_records.sale.total)})`);
}
