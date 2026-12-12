import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  BookOpen, Plus, Tags, Download, Printer, Eye, Pencil, Trash2, Paperclip, Search, ChevronUp, ChevronDown, X, Lock,
} from 'lucide-react'
import { api } from '../lib/api'
import { useApp, toast } from '../store/useApp'
import Modal, { ConfirmDialog } from '../components/ui/Modal'
import { EmptyState, Field } from '../components/ui'
import ReportPrintHeader from './reports/ReportPrintHeader'
import { downloadCSV } from './reports/common'
import { PAYMENT_METHODS, moneyFmt, toCents, centsStr, fmtDate, fetchReceipt, downloadReceipt } from '../lib/ledger'

const PAGE_SIZE = 25
const COLS = [
  ['date', 'Date'], ['number', 'Expense #'], ['category', 'Category'], ['description', 'Description'],
  ['vendor', 'Vendor'], ['payment_method', 'Payment'], ['amount', 'Amount', true], ['tax', 'Tax', true],
  ['total', 'Total', true], ['created_by', 'Added By'],
]

function Card({ label, value, sub }) {
  return (
    <div className="card kpi-card" style={{ padding: 16 }}>
      <div style={{ fontSize: 12, textTransform: 'uppercase', letterSpacing: '.06em', color: 'var(--text-muted)' }}>{label}</div>
      <div style={{ fontSize: 22, fontWeight: 700, marginTop: 4 }}>{value}</div>
      {sub && <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 2 }}>{sub}</div>}
    </div>
  )
}

export default function AccountLedger() {
  const can = useApp((s) => s.can)
  const features = useApp((s) => s.features)
  const featureOn = !features || features.account_ledger !== false
  const canView = can('ledger.view') && featureOn
  const canEdit = can('ledger.edit')

  const [filters, setFilters] = useState({ from: '', to: '', category_id: '', payment_method: '', q: '' })
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState({ key: 'date', dir: 'desc' })
  const [page, setPage] = useState(1)
  const [data, setData] = useState({ expenses: [], total: 0 })
  const [summary, setSummary] = useState(null)
  const [categories, setCategories] = useState([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(null)
  const [modal, setModal] = useState(null) // {type:'form'|'view'|'delete'|'categories', expense}
  const [printData, setPrintData] = useState(null) // full filtered set for Print / PDF

  const query = useMemo(() => {
    const p = new URLSearchParams()
    Object.entries(filters).forEach(([k, v]) => v && p.set(k, v))
    return p
  }, [filters])

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const p = new URLSearchParams(query)
      p.set('sort', sort.key); p.set('dir', sort.dir); p.set('page', page); p.set('limit', PAGE_SIZE)
      const [list, sum] = await Promise.all([api(`/ledger/expenses?${p}`), api(`/ledger/summary?${query}`)])
      setData(list)
      setSummary(sum)
    } catch (e) {
      setError(e.message)
    } finally {
      setLoading(false)
    }
  }, [query, sort, page])

  const loadCategories = useCallback(() => api('/ledger/categories').then(setCategories).catch(() => {}), [])

  useEffect(() => { if (canView) load() }, [load, canView])
  useEffect(() => { if (canView) loadCategories() }, [loadCategories, canView])
  // Debounce the search box.
  useEffect(() => {
    const t = setTimeout(() => { setPage(1); setFilters((f) => (f.q === search.trim() ? f : { ...f, q: search.trim() })) }, 300)
    return () => clearTimeout(t)
  }, [search])

  const fmt = useMemo(() => moneyFmt(summary?.currency), [summary?.currency])
  const setFilter = (k, v) => { setPage(1); setFilters((f) => ({ ...f, [k]: v })) }
  const toggleSort = (key) => setSort((s) => ({ key, dir: s.key === key && s.dir === 'desc' ? 'asc' : 'desc' }))
  const pages = Math.max(1, Math.ceil((data.total || 0) / PAGE_SIZE))
  const hasFilters = Object.values(filters).some(Boolean)

  if (!canView) {
    return featureOn
      ? <EmptyState icon={Lock} title="No access">Account Ledger is available to shop owners and managers.</EmptyState>
      : <EmptyState icon={Lock} title="Account Ledger is not enabled">This feature is turned off for your shop. Contact your Fixora administrator to enable it.</EmptyState>
  }

  const exportCSV = async () => {
    try {
      const r = await api(`/ledger/report?${query}`)
      downloadCSV('account-ledger.csv', r.expenses, [
        { label: 'Date', value: 'date' }, { label: 'Expense #', value: 'expenseNumber' },
        { label: 'Category', value: 'category' }, { label: 'Description', value: 'description' },
        { label: 'Vendor', value: 'vendor' }, { label: 'Reference', value: 'reference' },
        { label: 'Payment Method', value: 'paymentMethodLabel' },
        { label: 'Amount', value: (e) => Number(e.amount).toFixed(2) }, { label: 'Tax', value: (e) => Number(e.tax).toFixed(2) },
        { label: 'Total', value: (e) => Number(e.total).toFixed(2) }, { label: 'Currency', value: () => r.currency },
        { label: 'Added By', value: 'createdBy' }, { label: 'Notes', value: 'notes' },
      ])
      if (r.truncated) toast.warning('Export truncated', 'Only the first 5,000 rows were exported. Narrow the date range.')
    } catch (e) {
      toast.error('Export failed', e.message)
    }
  }

  // Print every filtered expense (not just the visible page), then drop the
  // print-only copy once the dialog closes.
  const doPrint = async () => {
    try {
      setPrintData(await api(`/ledger/report?${query}`))
      const clear = () => { setPrintData(null); window.removeEventListener('afterprint', clear) }
      window.addEventListener('afterprint', clear)
      setTimeout(() => window.print(), 200)
    } catch (e) {
      toast.error('Print failed', e.message)
    }
  }

  const doDelete = async (e) => {
    try {
      await api(`/ledger/expenses/${e.id}`, { method: 'DELETE' })
      toast.success('Expense deleted', e.expenseNumber)
      if (data.expenses.length === 1 && page > 1) setPage(page - 1)
      else load()
    } catch (err) {
      toast.error('Could not delete', err.message)
    }
  }

  const catName = categories.find((c) => String(c.id) === filters.category_id)?.name
  const pmName = PAYMENT_METHODS.find(([v]) => v === filters.payment_method)?.[1]
  const printExtra = [catName && `Category: ${catName}`, pmName && `Payment: ${pmName}`, filters.q && `Search: “${filters.q}”`].filter(Boolean).join('  ·  ')
  const printFilters = { from: filters.from ? new Date(`${filters.from}T00:00:00`) : null, to: filters.to ? new Date(`${filters.to}T00:00:00`) : null }

  return (
    <div className="stack gap-16 print-report">
      <ReportPrintHeader title="Account Ledger — Expense Report" filters={printFilters} extra={printExtra || null} />
      <div className="row no-print" style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: 12 }}>
        <div>
          <h2 style={{ margin: 0, display: 'flex', alignItems: 'center', gap: 8 }}><BookOpen size={22} /> Account Ledger</h2>
          <div style={{ color: 'var(--text-muted)', fontSize: 13 }}>Track shop operating expenses. Expenses are kept separate from invoices and payments.</div>
        </div>
        <div className="row gap-8" style={{ flexWrap: 'wrap' }}>
          <button className="btn btn-secondary" onClick={exportCSV}><Download size={16} /> CSV</button>
          <button className="btn btn-secondary" onClick={doPrint}><Printer size={16} /> Print / PDF</button>
          {canEdit && <button className="btn btn-secondary" onClick={() => setModal({ type: 'categories' })}><Tags size={16} /> Categories</button>}
          {canEdit && <button className="btn btn-primary" onClick={() => setModal({ type: 'form' })}><Plus size={16} /> Add Expense</button>}
        </div>
      </div>

      <div className="print-kpis" style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: 12 }}>
        <Card label="Total Expenses" value={summary ? fmt(summary.total) : '—'} sub={summary ? `${summary.count} records${hasFilters ? ' (filtered)' : ''}` : null} />
        <Card label="This Month" value={summary ? fmt(summary.monthTotal) : '—'} />
        <Card label="Today" value={summary ? fmt(summary.todayTotal) : '—'} sub={summary?.today ? fmtDate(summary.today) : null} />
        <Card label="This Year" value={summary ? fmt(summary.yearTotal) : '—'} />
      </div>

      <div className="card no-print" style={{ padding: 16, display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'end' }}>
        <Field label="From"><input type="date" className="input" value={filters.from} onChange={(e) => setFilter('from', e.target.value)} /></Field>
        <Field label="To"><input type="date" className="input" value={filters.to} min={filters.from || undefined} onChange={(e) => setFilter('to', e.target.value)} /></Field>
        <Field label="Category">
          <select className="input" value={filters.category_id} onChange={(e) => setFilter('category_id', e.target.value)} style={{ minWidth: 180 }}>
            <option value="">All categories</option>
            {categories.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </Field>
        <Field label="Payment method">
          <select className="input" value={filters.payment_method} onChange={(e) => setFilter('payment_method', e.target.value)}>
            <option value="">All methods</option>
            {PAYMENT_METHODS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </Field>
        <Field label="Search" className="grow">
          <div className="input-wrap">
            <Search size={16} />
            <input className="input" placeholder="Vendor, description, expense #, reference…" value={search} onChange={(e) => setSearch(e.target.value)} />
          </div>
        </Field>
        {hasFilters && <button className="btn btn-ghost" onClick={() => { setSearch(''); setPage(1); setFilters({ from: '', to: '', category_id: '', payment_method: '', q: '' }) }}><X size={16} /> Clear</button>}
      </div>

      {error && <div className="card" style={{ padding: 16, color: 'var(--danger)' }}>{error}</div>}

      {printData && <LedgerPrint data={printData} fmt={fmt} />}

      <div className={`table-wrap${printData ? ' no-print' : ''}`}>
        <table className="table">
          <thead>
            <tr>
              {COLS.map(([key, label, num]) => (
                <th key={key} className={num ? 'num' : ''} aria-sort={sort.key === key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
                  <button onClick={() => toggleSort(key)}>
                    {label}{sort.key === key && (sort.dir === 'asc' ? <ChevronUp size={14} /> : <ChevronDown size={14} />)}
                  </button>
                </th>
              ))}
              <th className="no-print">Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.expenses.map((e) => (
              <tr key={e.id}>
                <td style={{ whiteSpace: 'nowrap' }}>{fmtDate(e.date)}</td>
                <td style={{ whiteSpace: 'nowrap', fontWeight: 600 }}>{e.expenseNumber}</td>
                <td>{e.category}</td>
                <td style={{ maxWidth: 260 }}>{e.description}</td>
                <td>{e.vendor}</td>
                <td>{e.paymentMethodLabel}</td>
                <td className="num">{fmt(e.amount)}</td>
                <td className="num">{fmt(e.tax)}</td>
                <td className="num" style={{ fontWeight: 600 }}>{fmt(e.total)}</td>
                <td>{e.createdBy}</td>
                <td className="no-print" style={{ whiteSpace: 'nowrap' }}>
                  <button className="icon-btn sm" title="View" aria-label={`View ${e.expenseNumber}`} onClick={() => setModal({ type: 'view', expense: e })}><Eye size={16} /></button>
                  {canEdit && <button className="icon-btn sm" title="Edit" aria-label={`Edit ${e.expenseNumber}`} onClick={() => setModal({ type: 'form', expense: e })}><Pencil size={16} /></button>}
                  {canEdit && <button className="icon-btn sm" title="Delete" aria-label={`Delete ${e.expenseNumber}`} onClick={() => setModal({ type: 'delete', expense: e })}><Trash2 size={16} /></button>}
                  {e.hasReceipt && <button className="icon-btn sm" title="Download receipt" aria-label={`Download receipt for ${e.expenseNumber}`} onClick={() => downloadReceipt(e).catch((err) => toast.error('Download failed', err.message))}><Paperclip size={16} /></button>}
                </td>
              </tr>
            ))}
            {!loading && data.expenses.length === 0 && (
              <tr><td colSpan={COLS.length + 1} style={{ textAlign: 'center', padding: 32, color: 'var(--text-muted)' }}>
                {hasFilters ? 'No expenses match these filters.' : 'No expenses recorded yet.'}
              </td></tr>
            )}
            {loading && data.expenses.length === 0 && (
              <tr><td colSpan={COLS.length + 1} style={{ textAlign: 'center', padding: 32, color: 'var(--text-muted)' }}>Loading…</td></tr>
            )}
          </tbody>
        </table>
      </div>

      <div className="row no-print" style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
        <div style={{ color: 'var(--text-muted)', fontSize: 13 }}>
          {data.total ? `Showing ${(page - 1) * PAGE_SIZE + 1}–${Math.min(page * PAGE_SIZE, data.total)} of ${data.total}` : ''}
        </div>
        <div className="row gap-8">
          <button className="btn btn-secondary btn-sm" disabled={page <= 1} onClick={() => setPage(page - 1)}>Previous</button>
          <span style={{ fontSize: 13 }}>Page {page} of {pages}</span>
          <button className="btn btn-secondary btn-sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>Next</button>
        </div>
      </div>

      {modal?.type === 'form' && (
        <ExpenseForm
          expense={modal.expense}
          categories={categories}
          today={summary?.today}
          currency={summary?.currency}
          onClose={() => setModal(null)}
          onSaved={() => { setModal(null); load(); loadCategories() }}
        />
      )}
      {modal?.type === 'view' && <ExpenseView expense={modal.expense} fmt={fmt} onClose={() => setModal(null)} />}
      {modal?.type === 'categories' && <CategoryManager categories={categories} onChanged={loadCategories} onClose={() => setModal(null)} />}
      <ConfirmDialog
        open={modal?.type === 'delete'}
        onClose={() => setModal(null)}
        onConfirm={() => doDelete(modal.expense)}
        title={`Delete ${modal?.expense?.expenseNumber || 'expense'}?`}
        body="This permanently removes the expense and its receipt. The deletion is recorded in the audit log."
        confirmLabel="Delete"
        danger
      />
    </div>
  )
}

function LedgerPrint({ data, fmt }) {
  const pct = (v) => (Number(data.total) ? `${((Number(v) / Number(data.total)) * 100).toFixed(1)}%` : '—')
  return (
    <div className="print-only stack gap-16">
      <div className="card" style={{ padding: 14 }}>
        <h3 style={{ margin: '0 0 10px' }}>Expenses by Category</h3>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>Category</th><th className="num">Count</th><th className="num">Amount</th><th className="num">Tax</th><th className="num">Total</th><th className="num">Share</th></tr></thead>
            <tbody>
              {data.byCategory.map((c) => (
                <tr key={c.category}><td>{c.category}</td><td className="num">{c.count}</td><td className="num">{fmt(c.amount)}</td><td className="num">{fmt(c.tax)}</td><td className="num">{fmt(c.total)}</td><td className="num">{pct(c.total)}</td></tr>
              ))}
              <tr className="rp-total"><td>Total</td><td className="num">{data.count}</td><td className="num">{fmt(data.amount)}</td><td className="num">{fmt(data.tax)}</td><td className="num">{fmt(data.total)}</td><td className="num">100%</td></tr>
            </tbody>
          </table>
        </div>
      </div>
      <div>
        <h3 style={{ margin: '0 0 10px' }}>Expense Details</h3>
        <div className="table-wrap">
          <table className="table">
            <thead><tr><th>Date</th><th>Expense #</th><th>Category</th><th>Vendor</th><th>Description</th><th>Payment</th><th className="num">Amount</th><th className="num">Tax</th><th className="num">Total</th></tr></thead>
            <tbody>
              {data.expenses.map((e) => (
                <tr key={e.id}>
                  <td style={{ whiteSpace: 'nowrap' }}>{fmtDate(e.date)}</td><td style={{ whiteSpace: 'nowrap' }}>{e.expenseNumber}</td><td>{e.category}</td><td>{e.vendor}</td><td>{e.description}</td><td>{e.paymentMethodLabel}</td>
                  <td className="num">{fmt(e.amount)}</td><td className="num">{fmt(e.tax)}</td><td className="num">{fmt(e.total)}</td>
                </tr>
              ))}
              <tr className="rp-total"><td colSpan={6}>Total ({data.count} expenses)</td><td className="num">{fmt(data.amount)}</td><td className="num">{fmt(data.tax)}</td><td className="num">{fmt(data.total)}</td></tr>
            </tbody>
          </table>
        </div>
        {data.truncated && <p style={{ fontSize: 9 }}>Totals include every expense; the detail list shows the first 5,000.</p>}
      </div>
    </div>
  )
}

const EMPTY = { date: '', categoryId: '', description: '', vendor: '', reference: '', paymentMethod: 'cash', amount: '', tax: '', notes: '' }

function ExpenseForm({ expense, categories, today, currency, onClose, onSaved }) {
  const editing = !!expense
  const [f, setF] = useState(() => (editing
    ? { ...EMPTY, ...expense, categoryId: String(expense.categoryId), amount: Number(expense.amount).toFixed(2), tax: Number(expense.tax) ? Number(expense.tax).toFixed(2) : '' }
    : { ...EMPTY, date: today || new Date().toLocaleDateString('en-CA') }))
  const [file, setFile] = useState(null)
  const [removeReceipt, setRemoveReceipt] = useState(false)
  const [errors, setErrors] = useState({})
  const [saving, setSaving] = useState(false)
  const fmt = useMemo(() => moneyFmt(currency), [currency])

  const set = (k) => (e) => { setF({ ...f, [k]: e.target.value }); setErrors({ ...errors, [k]: undefined }) }
  const amountC = toCents(f.amount)
  const taxC = toCents(f.tax)
  const totalC = Number.isNaN(amountC) || Number.isNaN(taxC) ? NaN : amountC + taxC

  const validate = () => {
    const e = {}
    if (!f.date) e.date = 'Date is required.'
    if (!f.categoryId) e.categoryId = 'Choose a category.'
    if (!f.description.trim()) e.description = 'Description is required.'
    if (!f.vendor.trim()) e.vendor = 'Vendor/Payee is required.'
    if (!f.paymentMethod) e.paymentMethod = 'Choose a payment method.'
    if (String(f.amount).trim() === '') e.amount = 'Amount is required.'
    else if (Number.isNaN(amountC)) e.amount = 'Enter a positive amount with up to 2 decimals.'
    else if (amountC <= 0) e.amount = 'Amount must be greater than zero.'
    if (Number.isNaN(taxC)) e.tax = 'Enter a positive tax amount with up to 2 decimals.'
    if (file && file.size > 10 * 1024 * 1024) e.file = 'Receipt must be 10 MB or smaller.'
    if (file && !/^(image\/(png|jpeg|webp)|application\/pdf)$/.test(file.type)) e.file = 'Receipt must be a PDF, PNG, JPG or WebP file.'
    setErrors(e)
    return Object.keys(e).length === 0
  }

  const save = async (ev) => {
    ev.preventDefault()
    if (!validate()) return
    setSaving(true)
    try {
      const body = {
        date: f.date, categoryId: f.categoryId, description: f.description, vendor: f.vendor, reference: f.reference,
        paymentMethod: f.paymentMethod, amount: centsStr(amountC), tax: centsStr(taxC), notes: f.notes,
      }
      const saved = await api(editing ? `/ledger/expenses/${expense.id}` : '/ledger/expenses', { method: editing ? 'PUT' : 'POST', body })
      try {
        if (file) {
          const form = new FormData()
          form.append('file', file)
          await api(`/ledger/expenses/${saved.id}/receipt`, { method: 'POST', form })
        } else if (removeReceipt && expense?.hasReceipt) {
          await api(`/ledger/expenses/${saved.id}/receipt`, { method: 'DELETE' })
        }
      } catch (e) {
        toast.warning(`${saved.expenseNumber} saved, but the receipt failed`, e.message)
        onSaved()
        return
      }
      toast.success(editing ? 'Expense updated' : 'Expense added', saved.expenseNumber)
      onSaved()
    } catch (e) {
      if (e.fields && Object.keys(e.fields).length) setErrors(e.fields)
      toast.error('Not saved', e.message)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      size="lg"
      title={editing ? `Edit ${expense.expenseNumber}` : 'Add Expense'}
      description="Expenses are recorded in the Account Ledger only and never change invoices or payments."
      footer={
        <>
          <button type="button" className="btn btn-secondary" onClick={onClose}>Cancel</button>
          <button type="submit" form="expense-form" className="btn btn-primary" disabled={saving}>{saving ? 'Saving…' : editing ? 'Save changes' : 'Add expense'}</button>
        </>
      }
    >
      <form id="expense-form" onSubmit={save} noValidate className="form-grid">
        <Field label="Date" required error={errors.date}><input type="date" className="input" value={f.date} onChange={set('date')} /></Field>
        <Field label="Category" required error={errors.categoryId}>
          <select className="input" value={f.categoryId} onChange={set('categoryId')}>
            <option value="">Choose…</option>
            {categories.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </Field>
        <Field label="Description" required error={errors.description} className="span-2">
          <input className="input" maxLength={500} value={f.description} onChange={set('description')} />
        </Field>
        <Field label="Vendor / Payee" required error={errors.vendor}><input className="input" maxLength={200} value={f.vendor} onChange={set('vendor')} /></Field>
        <Field label="Reference #" hint="Optional — invoice, check or transaction #" error={errors.reference}><input className="input" maxLength={100} value={f.reference} onChange={set('reference')} /></Field>
        <Field label="Payment Method" required error={errors.paymentMethod}>
          <select className="input" value={f.paymentMethod} onChange={set('paymentMethod')}>
            {PAYMENT_METHODS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </Field>
        <Field label={`Amount${currency ? ` (${currency})` : ''}`} required error={errors.amount}>
          <input className="input" inputMode="decimal" placeholder="0.00" value={f.amount} onChange={set('amount')} />
        </Field>
        <Field label="Tax" hint="Optional" error={errors.tax}><input className="input" inputMode="decimal" placeholder="0.00" value={f.tax} onChange={set('tax')} /></Field>
        <Field label="Total (Amount + Tax)">
          <div className="input" style={{ display: 'flex', alignItems: 'center', fontWeight: 700, background: 'var(--surface-hover)' }}>{Number.isNaN(totalC) ? '—' : fmt(totalC / 100)}</div>
        </Field>
        <Field label="Notes" error={errors.notes} className="span-2">
          <textarea className="input" rows={3} maxLength={2000} value={f.notes} onChange={set('notes')} style={{ height: 'auto', paddingTop: 8 }} />
        </Field>
        <Field label="Receipt" hint="Optional — PDF, PNG, JPG or WebP, up to 10 MB" error={errors.file} className="span-2">
          {editing && expense.hasReceipt && !file && (
            <label className="row gap-8" style={{ fontSize: 13, marginBottom: 6 }}>
              <input type="checkbox" checked={removeReceipt} onChange={(e) => setRemoveReceipt(e.target.checked)} />
              Remove current receipt ({expense.receiptName})
            </label>
          )}
          <input type="file" accept="application/pdf,image/png,image/jpeg,image/webp" onChange={(e) => { setFile(e.target.files?.[0] || null); setErrors({ ...errors, file: undefined }) }} />
        </Field>
      </form>
    </Modal>
  )
}

function ExpenseView({ expense: e, fmt, onClose }) {
  const [preview, setPreview] = useState(null)
  const [previewErr, setPreviewErr] = useState(null)
  useEffect(() => {
    if (!e.hasReceipt) return
    let url
    fetchReceipt(e.id).then((b) => { url = URL.createObjectURL(b); setPreview({ url, type: b.type }) }).catch((err) => setPreviewErr(err.message))
    return () => url && URL.revokeObjectURL(url)
  }, [e.id, e.hasReceipt])
  const row = (k, v) => (
    <div style={{ display: 'grid', gridTemplateColumns: '140px 1fr', gap: 8, padding: '6px 0', borderBottom: '1px solid var(--border)' }}>
      <div style={{ color: 'var(--text-muted)', fontSize: 13 }}>{k}</div><div>{v || '—'}</div>
    </div>
  )
  return (
    <Modal open onClose={onClose} size="lg" title={e.expenseNumber} description={`${e.category} · ${fmtDate(e.date)}`}
      footer={<>
        {e.hasReceipt && <button className="btn btn-secondary" onClick={() => downloadReceipt(e).catch((err) => toast.error('Download failed', err.message))}><Download size={16} /> Download receipt</button>}
        <button className="btn btn-primary" onClick={onClose}>Close</button>
      </>}>
      {row('Date', fmtDate(e.date))}
      {row('Category', e.category)}
      {row('Description', e.description)}
      {row('Vendor / Payee', e.vendor)}
      {row('Reference #', e.reference)}
      {row('Payment Method', e.paymentMethodLabel)}
      {row('Amount', fmt(e.amount))}
      {row('Tax', fmt(e.tax))}
      {row('Total', <strong>{fmt(e.total)}</strong>)}
      {row('Notes', e.notes && <span style={{ whiteSpace: 'pre-wrap' }}>{e.notes}</span>)}
      {row('Added By', `${e.createdBy} · ${new Date(e.createdAt).toLocaleString()}`)}
      {e.updatedAt !== e.createdAt && row('Last Updated', `${e.updatedBy} · ${new Date(e.updatedAt).toLocaleString()}`)}
      {e.hasReceipt && (
        <div style={{ marginTop: 14 }}>
          <div style={{ fontWeight: 600, marginBottom: 6 }}>Receipt — {e.receiptName}</div>
          {previewErr && <div style={{ color: 'var(--danger)' }}>{previewErr}</div>}
          {preview && (preview.type === 'application/pdf'
            ? <iframe title="Receipt preview" src={preview.url} style={{ width: '100%', height: 420, border: '1px solid var(--border)', borderRadius: 8 }} />
            : <img alt={`Receipt for ${e.expenseNumber}`} src={preview.url} style={{ maxWidth: '100%', maxHeight: 420, border: '1px solid var(--border)', borderRadius: 8 }} />)}
        </div>
      )}
    </Modal>
  )
}

function CategoryManager({ categories, onChanged, onClose }) {
  const [name, setName] = useState('')
  const [err, setErr] = useState(null)
  const [busy, setBusy] = useState(false)
  const add = async (ev) => {
    ev.preventDefault()
    if (!name.trim()) { setErr('Enter a category name.'); return }
    setBusy(true)
    try {
      await api('/ledger/categories', { method: 'POST', body: { name } })
      toast.success('Category added', name.trim())
      setName(''); setErr(null)
      onChanged()
    } catch (e) {
      setErr(e.fields?.name || e.message)
    } finally {
      setBusy(false)
    }
  }
  const remove = async (c) => {
    try {
      await api(`/ledger/categories/${c.id}`, { method: 'DELETE' })
      toast.success('Category removed', c.name)
      onChanged()
    } catch (e) {
      toast.error('Could not remove', e.message)
    }
  }
  return (
    <Modal open onClose={onClose} title="Expense Categories" description="Built-in categories are always available. Custom categories apply to your shop only."
      footer={<button className="btn btn-primary" onClick={onClose}>Done</button>}>
      <form onSubmit={add} className="row gap-8" style={{ alignItems: 'start', marginBottom: 12 }}>
        <Field error={err} className="grow"><input className="input" maxLength={80} placeholder="New category name" value={name} onChange={(e) => { setName(e.target.value); setErr(null) }} /></Field>
        <button className="btn btn-primary" disabled={busy}><Plus size={16} /> Add</button>
      </form>
      <div style={{ maxHeight: 360, overflow: 'auto' }}>
        {categories.map((c) => (
          <div key={c.id} className="row" style={{ justifyContent: 'space-between', padding: '8px 0', borderBottom: '1px solid var(--border)' }}>
            <div>{c.name} {c.builtin ? <span className="badge" style={{ marginLeft: 6 }}>Built-in</span> : <span className="badge badge-brand" style={{ marginLeft: 6 }}>Custom</span>}</div>
            <div className="row gap-8">
              <span style={{ fontSize: 12, color: 'var(--text-muted)' }}>{c.used} used</span>
              {!c.builtin && <button className="icon-btn sm" title={c.used ? 'In use — reassign expenses first' : 'Delete'} aria-label={`Delete ${c.name}`} disabled={c.used > 0} onClick={() => remove(c)}><Trash2 size={16} /></button>}
            </div>
          </div>
        ))}
      </div>
    </Modal>
  )
}
