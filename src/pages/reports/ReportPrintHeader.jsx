import { useSettings, logoUrl } from '../../store/useSettings'
import { useApp } from '../../store/useApp'
import { toDateStr } from './common'

const fmtDay = (d) => new Date(`${toDateStr(d)}T00:00:00`).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })

/**
 * Print-only letterhead for reports (hidden on screen, shown via @media print).
 * Shop logo + contact, report title, period, prepared-by and generated time,
 * and the page footer comes from @page report (layout.css), so "Print / Save
 * as PDF" produces a formal, branded report.
 */
export default function ReportPrintHeader({ title, filters, extra }) {
  const settings = useSettings((s) => s.data) || {}
  const shop = settings.shop || {}
  const user = useApp((s) => s.user)
  const logo = logoUrl(settings.printing, user?.companyId)
  const addr = [shop.street, shop.city && [shop.city, shop.state, shop.zip].filter(Boolean).join(', ')].filter(Boolean).join(', ')
  const contact = [shop.phone, shop.email, shop.website].filter(Boolean).join('  ·  ')
  const now = new Date().toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
  const from = filters?.from ? fmtDay(filters.from) : null
  const to = filters?.to ? fmtDay(filters.to) : null
  const range = from && to ? (from === to ? from : `${from} – ${to}`) : from ? `From ${from}` : to ? `Through ${to}` : 'All dates'
  const shopName = shop.shopName || 'Fixora'
  return (
      <div className="report-print-header">
        <div className="rph-band" />
        <div className="rph-top">
          <div className="rph-brand">
            {logo && <img className="rph-logo" src={logo} alt="" />}
            <div>
              <div className="rph-shop">{shopName}</div>
              {addr && <div className="rph-contact">{addr}</div>}
              {contact && <div className="rph-contact">{contact}</div>}
            </div>
          </div>
          <div className="rph-titleblock">
            <div className="rph-kicker">Financial Report</div>
            <div className="rph-title">{title}</div>
          </div>
        </div>
        <div className="rph-meta">
          <div><span>Reporting period</span><strong>{range}</strong></div>
          <div><span>Prepared by</span><strong>{user?.name || '—'}</strong></div>
          <div><span>Generated</span><strong>{now}</strong></div>
        </div>
        {extra && <div className="rph-extra">{extra}</div>}
      </div>
  )
}
