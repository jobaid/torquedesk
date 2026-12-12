import { useApp } from '../store/useApp'
import { ApiError } from './api'

export const PAYMENT_METHODS = [
  ['cash', 'Cash'], ['credit_card', 'Credit Card'], ['debit_card', 'Debit Card'],
  ['bank_transfer', 'Bank Transfer'], ['check', 'Check'], ['other', 'Other'],
]

// Currency comes from the shop (server), never hardcoded in the UI.
export const moneyFmt = (currency) => {
  let f
  try { f = new Intl.NumberFormat(undefined, { style: 'currency', currency: currency || 'USD' }) }
  catch { f = new Intl.NumberFormat(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 }) }
  return (v) => f.format(Number(v) || 0)
}

// Exact cents from a user-entered string; NaN when invalid (no float drift).
export function toCents(s) {
  const t = String(s ?? '').trim()
  if (t === '') return 0
  const m = /^(\d{1,10})(?:\.(\d{0,2}))?$/.exec(t)
  if (!m) return NaN
  return Number(m[1]) * 100 + Number((m[2] || '').padEnd(2, '0'))
}
export const centsStr = (c) => `${Math.floor(c / 100)}.${String(c % 100).padStart(2, '0')}`

// "YYYY-MM-DD" → local display date without any timezone shift.
export const fmtDate = (d) => (d ? new Date(`${d}T00:00:00`).toLocaleDateString() : '')

export async function fetchReceipt(id, download = false) {
  const token = useApp.getState().user?.token
  const res = await fetch(`/api/ledger/expenses/${id}/receipt${download ? '?download=1' : ''}`, { headers: { Authorization: `Bearer ${token}` } })
  if (!res.ok) throw new ApiError(res.status, 'Could not load the receipt.')
  return res.blob()
}

export async function downloadReceipt(e) {
  const url = URL.createObjectURL(await fetchReceipt(e.id, true))
  const a = document.createElement('a')
  a.href = url
  a.download = e.receiptName || `${e.expenseNumber}-receipt`
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60_000)
}
