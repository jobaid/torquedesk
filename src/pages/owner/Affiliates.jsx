import { Fragment, useCallback, useEffect, useState } from 'react'
import { Check, X, Pause, Play, Copy } from 'lucide-react'
import { Link } from 'react-router-dom'
import { ownerApi } from '../../store/useOwner'
import { Card, PageHeader, Btn, Input, Select, Th, Td } from './primitives'

const STATUS_STYLE = {
  pending:   { bg: '#ffedd5', fg: '#c2410c', label: 'Waiting for review' },
  active:    { bg: '#d1fae5', fg: '#047857', label: 'Active' },
  suspended: { bg: '#fee2e2', fg: '#b91c1c', label: 'Suspended' },
  rejected:  { bg: '#e2e8f0', fg: '#000000', label: 'Rejected' },
  approved:  { bg: '#dbeafe', fg: '#1d4ed8', label: 'Ready to pay' },
  paid:      { bg: '#d1fae5', fg: '#047857', label: 'Paid' },
  voided:    { bg: '#e2e8f0', fg: '#000000', label: 'Voided' },
}
const CONV_PENDING = { bg: '#ffedd5', fg: '#c2410c', label: 'In refund hold' }

function Pill({ status, conv }) {
  const s = conv && status === 'pending' ? CONV_PENDING : STATUS_STYLE[status] || STATUS_STYLE.rejected
  return (
    <span style={{ display: 'inline-block', padding: '2px 10px', borderRadius: 999, background: s.bg, color: s.fg, fontSize: 11, fontWeight: 600, whiteSpace: 'nowrap' }}>
      {s.label}
    </span>
  )
}

const BASE = typeof window !== 'undefined' && window.location.pathname.startsWith('/owner') ? '/owner' : '/portal/admin'
const SHOP_COMMISSION = { pending: 'Paid · commission on hold', approved: 'Paid · commission ready to pay', paid: 'Paid · commission paid', voided: 'Refunded · no commission' }

const fmt = (d) => (d ? new Date(d).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' }) : '—')

export default function Affiliates() {
  const [tab, setTab] = useState('partners')
  const [notice, setNotice] = useState('')
  return (
    <div>
      <PageHeader
        title="Affiliates"
        subtitle="Partners who apply at www.fixoraerp.com/affiliates. Approve them here, see who sends you shops, and record commission payouts."
      />
      <div style={{ display: 'flex', gap: 8, marginBottom: 14 }}>
        <Btn variant={tab === 'partners' ? 'primary' : 'secondary'} onClick={() => setTab('partners')}>Partners</Btn>
        <Btn variant={tab === 'commissions' ? 'primary' : 'secondary'} onClick={() => setTab('commissions')}>Commissions</Btn>
      </div>
      {notice && (
        <Card style={{ marginBottom: 14, padding: 12, background: notice.startsWith('Could not') ? '#fef2f2' : '#ecfdf5', color: notice.startsWith('Could not') ? '#b91c1c' : '#047857' }}>
          {notice}
        </Card>
      )}
      {tab === 'partners' ? <Partners setNotice={setNotice} /> : <Commissions setNotice={setNotice} />}
    </div>
  )
}

function Partners({ setNotice }) {
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState({})
  const [open, setOpen] = useState(null)
  const [edit, setEdit] = useState({})

  const load = useCallback(() => {
    ownerApi('/affiliates').then((r) => { setRows(r); setError(null) }).catch((e) => setError(e.message))
  }, [])
  useEffect(() => { load() }, [load])

  async function update(row, body, done) {
    setBusy((b) => ({ ...b, [row.id]: true }))
    setNotice('')
    try {
      await ownerApi(`/affiliates/${row.id}`, { method: 'PATCH', body })
      setNotice(done)
      load()
    } catch (e) {
      setNotice(`Could not update ${row.name}: ${e.message}`)
    } finally {
      setBusy((b) => ({ ...b, [row.id]: false }))
    }
  }

  function copy(text) {
    navigator.clipboard?.writeText(text).then(() => setNotice('Link copied.'), () => setNotice(`Could not copy. The link is ${text}`))
  }

  if (error) return <Card style={{ color: '#dc2626' }}>Could not load affiliates: {error}</Card>
  if (!rows) return <Card>Loading…</Card>
  if (rows.length === 0) return <Card style={{ padding: 40, textAlign: 'center' }}>No applications yet. Share www.fixoraerp.com/affiliates to get your first partners.</Card>

  return (
    <Card style={{ padding: 0, overflowX: 'auto' }}>
      <table style={{ width: '100%', borderCollapse: 'collapse' }}>
        <thead><tr>
          <Th>Partner</Th><Th>Status</Th><Th right>Clicks</Th><Th right>Demos</Th><Th right>Signups</Th><Th right>Paying shops</Th>
          <Th right>Per shop</Th><Th right>Owed</Th><Th right>Paid</Th><Th right>Actions</Th>
        </tr></thead>
        <tbody>
          {rows.map((r) => (
            <Fragment key={r.id}>
              <tr>
                <Td>
                  <div style={{ fontWeight: 600, cursor: 'pointer' }} onClick={() => setOpen(open === r.id ? null : r.id)} title="Show details">
                    {r.name}{r.company ? <span style={{ fontWeight: 400 }}> · {r.company}</span> : null}
                  </div>
                  <a href={`mailto:${r.email}`} style={{ fontSize: 12, color: '#2554f5' }}>{r.email}</a>
                  <div style={{ fontSize: 11, color: '#64748b' }}>{r.trackingId} · applied {fmt(r.createdAt)}</div>
                </Td>
                <Td><Pill status={r.status} /></Td>
                <Td right>{r.clicks}</Td>
                <Td right><button onClick={() => setOpen(r.id)} style={linkBtn} title="Show demo requests">{r.demoRequests}</button></Td>
                <Td right><button onClick={() => setOpen(r.id)} style={linkBtn} title="Show referred shops">{r.signups}</button></Td>
                <Td right>{r.payingShops}</Td>
                <Td right>
                  <div style={{ display: 'inline-flex', gap: 4, alignItems: 'center' }}>
                    $<Input
                      type="number" min="0" step="1" style={{ width: 80, padding: '4px 6px' }}
                      value={edit[r.id] ?? r.commission}
                      onChange={(e) => setEdit((x) => ({ ...x, [r.id]: e.target.value }))}
                    />
                    {edit[r.id] != null && edit[r.id] !== r.commission && (
                      <Btn
                        variant="secondary" disabled={busy[r.id]} title="Save commission"
                        onClick={() => update(r, { commission: Number(edit[r.id]) }, `Commission for ${r.name} set to $${Number(edit[r.id]).toFixed(2)} per paying shop.`).then(() => setEdit((x) => ({ ...x, [r.id]: undefined })))}
                      ><Check size={13} /></Btn>
                    )}
                  </div>
                </Td>
                <Td right>${r.owed}</Td>
                <Td right>${r.paid}</Td>
                <Td right>
                  <div style={{ display: 'inline-flex', gap: 6 }}>
                    {r.status === 'pending' && <>
                      <Btn disabled={busy[r.id]} onClick={() => update(r, { status: 'active' }, `${r.name} approved. Their links were emailed to ${r.email}.`)}><Check size={13} />Approve</Btn>
                      <Btn variant="secondary" disabled={busy[r.id]} onClick={() => update(r, { status: 'rejected' }, `${r.name} rejected.`)} title="Reject"><X size={13} /></Btn>
                    </>}
                    {r.status === 'active' && <>
                      <Btn variant="secondary" onClick={() => copy(r.links.home)} title="Copy referral link"><Copy size={13} /></Btn>
                      <Btn variant="secondary" disabled={busy[r.id]} onClick={() => update(r, { status: 'suspended' }, `${r.name} suspended. Their links stop tracking now.`)} title="Suspend"><Pause size={13} /></Btn>
                    </>}
                    {(r.status === 'suspended' || r.status === 'rejected') && (
                      <Btn variant="secondary" disabled={busy[r.id]} onClick={() => update(r, { status: 'active' }, `${r.name} is active again.`)} title="Activate"><Play size={13} /></Btn>
                    )}
                  </div>
                </Td>
              </tr>
              {open === r.id && (
                <tr>
                  <td colSpan={10} style={{ background: '#f8fafc', padding: '8px 12px', borderBottom: '1px solid #e2e8f0' }}>
                    <div style={{ fontSize: 12, display: 'grid', gap: 6, padding: '4px 0' }}>
                      <div><b>How they'll promote Fixora:</b> <span style={{ whiteSpace: 'pre-wrap' }}>{r.promotion}</span></div>
                      {r.website && <div><b>Website:</b> {r.website}</div>}
                      <div><b>Payout:</b> {r.payoutMethod === 'paypal' ? `PayPal ${r.payoutEmail}` : r.payoutMethod === 'bank' ? 'Bank transfer (ask for details)' : 'Not given'}</div>
                      <div><b>Links:</b> {Object.values(r.links).join('  ·  ')}</div>
                      <div style={{ marginTop: 8 }}>
                        <b>Shops referred ({r.shops.length})</b>
                        {r.shops.length === 0 ? <div style={{ color: '#64748b' }}>No signups from this partner yet.</div> : (
                          <table style={{ marginTop: 4, borderCollapse: 'collapse' }}>
                            <tbody>
                              {r.shops.map((c) => (
                                <tr key={c.id}>
                                  <td style={cell}><Link to={`${BASE}/companies/${c.id}`} style={{ color: '#2554f5', fontWeight: 600 }}>{c.name}</Link></td>
                                  <td style={cell}>Signed up {fmt(c.signedUpAt)}</td>
                                  <td style={cell}>Account: {c.status}</td>
                                  <td style={cell}>{c.commission ? SHOP_COMMISSION[c.commission] : 'Not paid yet'}</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        )}
                      </div>
                      <div style={{ marginTop: 8 }}>
                        <b>Demo requests ({r.demos.length})</b>
                        {r.demos.length === 0 ? <div style={{ color: '#64748b' }}>None yet.</div> : (
                          <table style={{ marginTop: 4, borderCollapse: 'collapse' }}>
                            <tbody>
                              {r.demos.map((d, i) => (
                                <tr key={i}>
                                  <td style={cell}>{fmt(d.createdAt)}</td>
                                  <td style={cell}><b>{d.name}</b> {d.email}</td>
                                  <td style={cell}>{d.shop || '—'}</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        )}
                      </div>
                    </div>
                  </td>
                </tr>
              )}
            </Fragment>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

const linkBtn = { background: 'none', border: 0, padding: 0, color: '#2554f5', fontWeight: 600, cursor: 'pointer', textDecoration: 'underline' }
const cell = { padding: '3px 14px 3px 0', borderBottom: '1px solid #e2e8f0', whiteSpace: 'nowrap' }

function Commissions({ setNotice }) {
  const [status, setStatus] = useState('approved')
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState({})

  const load = useCallback(() => {
    ownerApi('/affiliate-conversions' + (status ? `?status=${status}` : '')).then((r) => { setRows(r); setError(null) }).catch((e) => setError(e.message))
  }, [status])
  useEffect(() => { load() }, [load])

  async function setTo(row, next, done) {
    setBusy((b) => ({ ...b, [row.id]: true }))
    setNotice('')
    try {
      await ownerApi(`/affiliate-conversions/${row.id}`, { method: 'PATCH', body: { status: next } })
      setNotice(done)
      load()
    } catch (e) {
      setNotice(`Could not update: ${e.message}`)
    } finally {
      setBusy((b) => ({ ...b, [row.id]: false }))
    }
  }

  return (
    <>
      <Card style={{ marginBottom: 14, padding: 14, display: 'flex', gap: 12, alignItems: 'center', flexWrap: 'wrap' }}>
        <Select value={status} onChange={(e) => setStatus(e.target.value)} style={{ width: 200 }}>
          <option value="approved">Ready to pay</option>
          <option value="pending">In refund hold</option>
          <option value="paid">Paid</option>
          <option value="voided">Voided</option>
          <option value="">All</option>
        </Select>
        <span style={{ fontSize: 12, color: '#64748b' }}>
          A commission is created when a referred shop pays its first invoice. It stays in a 30-day refund hold, then moves to Ready to pay. Pay the partner, then mark it Paid.
        </span>
      </Card>
      {error && <Card style={{ color: '#dc2626' }}>Could not load commissions: {error}</Card>}
      {!rows && !error && <Card>Loading…</Card>}
      {rows && (rows.length === 0 ? (
        <Card style={{ padding: 40, textAlign: 'center' }}>No commissions with this status.</Card>
      ) : (
        <Card style={{ padding: 0, overflowX: 'auto' }}>
          <table style={{ width: '100%', borderCollapse: 'collapse' }}>
            <thead><tr>
              <Th>Created</Th><Th>Partner</Th><Th>Pay to</Th><Th>Referred shop</Th><Th right>Shop paid</Th><Th right>Commission</Th><Th>Status</Th><Th right>Actions</Th>
            </tr></thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id}>
                  <Td style={{ whiteSpace: 'nowrap' }}>{fmt(r.createdAt)}</Td>
                  <Td><div style={{ fontWeight: 600 }}>{r.affiliate}</div><div style={{ fontSize: 12 }}>{r.affiliateEmail}</div></Td>
                  <Td style={{ fontSize: 12 }}>{r.payoutMethod === 'paypal' ? `PayPal ${r.payoutEmail}` : r.payoutMethod === 'bank' ? 'Bank transfer' : '—'}</Td>
                  <Td>{r.shop || '—'}</Td>
                  <Td right>${r.amount}</Td>
                  <Td right bold>${r.commission}</Td>
                  <Td>
                    <Pill status={r.status} conv />
                    <div style={{ fontSize: 11, marginTop: 4 }}>
                      {r.status === 'pending' && `Ready ${fmt(r.matureAt)}`}
                      {r.status === 'paid' && `Paid ${fmt(r.paidAt)}`}
                      {r.status === 'voided' && r.note}
                    </div>
                  </Td>
                  <Td right>
                    <div style={{ display: 'inline-flex', gap: 6 }}>
                      {r.status === 'approved' && (
                        <Btn disabled={busy[r.id]} onClick={() => setTo(r, 'paid', `Marked $${r.commission} to ${r.affiliate} as paid.`)}><Check size={13} />Mark paid</Btn>
                      )}
                      {(r.status === 'pending' || r.status === 'approved') && (
                        <Btn variant="secondary" disabled={busy[r.id]} onClick={() => window.confirm(`Void the $${r.commission} commission for ${r.affiliate}? They won't be paid for this shop.`) && setTo(r, 'voided', 'Commission voided.')} title="Void"><X size={13} /></Btn>
                      )}
                      {r.status === 'paid' && (
                        <Btn variant="secondary" disabled={busy[r.id]} onClick={() => setTo(r, 'approved', 'Moved back to Ready to pay.')}>Undo paid</Btn>
                      )}
                    </div>
                  </Td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      ))}
    </>
  )
}
