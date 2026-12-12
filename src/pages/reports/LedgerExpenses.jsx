import { useEffect, useMemo, useState } from 'react'
import { Download } from 'lucide-react'
import { api } from '../../lib/api'
import { toDateStr, logExport, downloadCSV } from './common'
import { moneyFmt, fmtDate } from '../../lib/ledger'
import { useApp } from '../../store/useApp'

/**
 * Optional "Account Ledger Expenses" block for a report. Renders nothing (and
 * fetches nothing) unless the manager ticked "Include Account Ledger Expenses",
 * so the existing report is byte-for-byte unchanged when it is off.
 * `revenue` (optional) adds the operational summary: Revenue − Expenses.
 */
export default function LedgerExpenses({ filters, report, revenue, revenueLabel = 'Total Revenue' }) {
  const featureOn = useApp((s) => !s.features || s.features.account_ledger !== false)
  const on = !!filters?.includeExpenses && featureOn
  const from = filters?.from ? toDateStr(filters.from) : ''
  const to = filters?.to ? toDateStr(filters.to) : ''
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)

  useEffect(() => {
    if (!on) return
    let cancelled = false
    setError(null)
    const p = new URLSearchParams()
    if (from) p.set('from', from)
    if (to) p.set('to', to)
    api(`/ledger/report?${p}`)
      .then((d) => { if (!cancelled) setData(d) })
      .catch((e) => { if (!cancelled) setError(e.message) })
    return () => { cancelled = true }
  }, [on, from, to])

  const fmt = useMemo(() => moneyFmt(data?.currency), [data?.currency])
  if (!on) return null
  if (error) return <div className="card" style={{ padding: 16, color: 'var(--danger)' }}>Account Ledger expenses could not be loaded: {error}</div>
  if (!data) return <div className="card" style={{ padding: 16, color: 'var(--text-muted)' }}>Loading Account Ledger expenses…</div>

  // Integer cents so Revenue − Expenses never drifts.
  const cents = (v) => Math.round((Number(v) || 0) * 100)
  const hasRevenue = revenue !== undefined && revenue !== null
  const netC = hasRevenue ? cents(revenue) - cents(data.total) : 0
  const pctOf = (v) => (Number(data.total) ? ((Number(v) / Number(data.total)) * 100).toFixed(1) + '%' : '—')
  const file = `${report || 'report'}-ledger-expenses-${from || 'all'}_${to || 'all'}`

  const exportDetails = () => {
    logExport(`${report}/ledger-expenses`, 'csv', filters)
    downloadCSV(`${file}.csv`, data.expenses, [
      { label: 'Date', value: 'date' }, { label: 'Expense #', value: 'expenseNumber' }, { label: 'Category', value: 'category' },
      { label: 'Vendor', value: 'vendor' }, { label: 'Description', value: 'description' }, { label: 'Payment Method', value: 'paymentMethodLabel' },
      { label: 'Amount', value: (e) => Number(e.amount).toFixed(2) }, { label: 'Tax', value: (e) => Number(e.tax).toFixed(2) },
      { label: 'Total', value: (e) => Number(e.total).toFixed(2) }, { label: 'Currency', value: () => data.currency },
    ])
  }
  const exportCategories = () => {
    logExport(`${report}/ledger-categories`, 'csv', filters)
    const rows = [...data.byCategory, { category: 'TOTAL', count: data.count, amount: data.amount, tax: data.tax, total: data.total }]
    if (hasRevenue) rows.push({ category: revenueLabel, total: revenue }, { category: 'Net Amount After Expenses (operational)', total: (netC / 100).toFixed(2) })
    downloadCSV(`${file}-summary.csv`, rows, [
      { label: 'Category', value: 'category' }, { label: 'Count', value: 'count' },
      { label: 'Amount', value: (r) => (r.amount == null ? '' : Number(r.amount).toFixed(2)) },
      { label: 'Tax', value: (r) => (r.tax == null ? '' : Number(r.tax).toFixed(2)) },
      { label: 'Total', value: (r) => Number(r.total).toFixed(2) }, { label: 'Currency', value: () => data.currency },
    ])
  }

  const tile = (label, value, strong) => (
    <div className="kpi-card" style={{ padding: '10px 14px', borderRadius: 10, background: 'var(--surface-raised, rgba(127,127,127,0.08))' }}>
      <div style={{ fontSize: 11, textTransform: 'uppercase', letterSpacing: '.06em', color: 'var(--text-muted)' }}>{label}</div>
      <div style={{ fontSize: strong ? 20 : 16, fontWeight: strong ? 700 : 500 }}>{value}</div>
    </div>
  )
  const grid = { display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))', gap: 10 }

  return (
    <div className="stack gap-16 ledger-expenses-section">
      {hasRevenue && (
        <div className="card" style={{ padding: 18 }}>
          <h3 style={{ margin: '0 0 10px', fontSize: 15 }}>Operational Summary</h3>
          <div style={grid}>
            {tile(revenueLabel, fmt(revenue))}
            {tile('Total Expenses', fmt(data.total))}
            {tile('Net Amount After Expenses', fmt(netC / 100), true)}
          </div>
          <div style={{ fontSize: 12, color: 'var(--text-muted)', marginTop: 10 }}>
            Operational summary only — this is not net profit or taxable profit. Expenses come from the Account Ledger and do not change any invoice, sale or payment record.
          </div>
        </div>
      )}

      <div className="card" style={{ padding: 18 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap', marginBottom: 10 }}>
          <h3 style={{ margin: 0, fontSize: 15 }}>Account Ledger Expenses</h3>
          <div className="row gap-8 no-print">
            <button className="btn btn-secondary btn-sm" onClick={exportCategories}><Download size={14} /> Summary CSV</button>
            <button className="btn btn-secondary btn-sm" onClick={exportDetails}><Download size={14} /> Expenses CSV</button>
          </div>
        </div>
        <div style={grid}>
          {tile('Total Expenses', fmt(data.total), true)}
          {tile('Expense Count', data.count)}
          {tile('Amount (pre-tax)', fmt(data.amount))}
          {tile('Tax Paid', fmt(data.tax))}
        </div>
        {data.truncated && <div style={{ fontSize: 12, color: 'var(--warn, #92400e)', marginTop: 8 }}>Totals include every expense; the detail list shows the first 5,000.</div>}

        {data.count === 0 ? (
          <div style={{ color: 'var(--text-muted)', marginTop: 12 }}>No Account Ledger expenses in this period.</div>
        ) : (
          <>
            <h4 style={{ margin: '16px 0 8px', fontSize: 14 }}>Expenses by Category</h4>
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>Category</th><th className="num">Count</th><th className="num">Amount</th><th className="num">Tax</th><th className="num">Total</th><th className="num">Share</th></tr></thead>
                <tbody>
                  {data.byCategory.map((c) => (
                    <tr key={c.category}><td>{c.category}</td><td className="num">{c.count}</td><td className="num">{fmt(c.amount)}</td><td className="num">{fmt(c.tax)}</td><td className="num">{fmt(c.total)}</td><td className="num">{pctOf(c.total)}</td></tr>
                  ))}
                  <tr className="rp-total" style={{ fontWeight: 700 }}><td>Total</td><td className="num">{data.count}</td><td className="num">{fmt(data.amount)}</td><td className="num">{fmt(data.tax)}</td><td className="num">{fmt(data.total)}</td><td className="num">100%</td></tr>
                </tbody>
              </table>
            </div>

            <h4 style={{ margin: '16px 0 8px', fontSize: 14 }}>Expenses by Payment Method</h4>
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>Payment Method</th><th className="num">Count</th><th className="num">Total</th></tr></thead>
                <tbody>
                  {data.byPaymentMethod.map((m) => (
                    <tr key={m.paymentMethod}><td>{m.paymentMethod}</td><td className="num">{m.count}</td><td className="num">{fmt(m.total)}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>

            <h4 style={{ margin: '16px 0 8px', fontSize: 14 }}>Expense Details</h4>
            <div className="table-wrap">
              <table className="table">
                <thead><tr><th>Date</th><th>Expense #</th><th>Category</th><th>Vendor</th><th>Description</th><th className="num">Amount</th><th className="num">Tax</th><th className="num">Total</th></tr></thead>
                <tbody>
                  {data.expenses.map((e) => (
                    <tr key={e.id}>
                      <td style={{ whiteSpace: 'nowrap' }}>{fmtDate(e.date)}</td><td>{e.expenseNumber}</td><td>{e.category}</td><td>{e.vendor}</td><td>{e.description}</td>
                      <td className="num">{fmt(e.amount)}</td><td className="num">{fmt(e.tax)}</td><td className="num">{fmt(e.total)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
    </div>
  )
}
