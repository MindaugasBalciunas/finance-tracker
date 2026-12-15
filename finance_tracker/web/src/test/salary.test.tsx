import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { SalaryWaterfall } from '../pages/home/Salary'
import { LeftToSpend } from '../pages/Home'
import type { FreeMoney, Overview } from '../lib/types'

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

// Prod, 15 Dec 2026: €237.84 left to spend read as too little, because
// €733.75 of the same salary sat in funds and the plan was €408.91 over it.
const dec: FreeMoney = { income: 6050, fixed: 2361.66, saving: 1200, free: 2488.34, spent: 1516.75,
  essential: 694.87, optional: 821.88, unreviewed: 0, in_funds: 733.75, left_to_spend: 237.84 }
const pulse = (o: Partial<Overview['plan']> = {}) => ({
  safe_to_spend: 237.84, income_base: 6050, income_actual: 6055.13, free_spent: 1027.47, days_left: 17, per_day_left: 13.99,
  fixed_planned: 2361.66, fixed_spent: 0, saving_planned: 1200, saved_actual: 1200, fund_set_aside: 1130, fund_overdrawn: 93.03,
  over_income: 408.91, over_items: [{ name: 'Travel', line: 'Travel', kind: 'fund', amount: 650 }, { name: 'Kristina present', line: 'Dating', kind: 'planned', amount: 440 }],
  funds_over: [{ name: 'Gifts', spent: 303.03, budgeted: 210, remaining: -93.03 }],
  fixed: [{ name: 'Alimony', budgeted: 1000, spent: 0, due: '2026-12-17' }, { name: 'Loan payments', budgeted: 1361.66, spent: 0, due: '2026-12-16' }],
  lines_left: 739.78, free: { in_funds: 1465.73 }, projected_left: -988.85, days: [], over: [],
  ...o,
}) as Overview['plan']

const fund = (id: number, name: string, available: number) => ({ id, name, kind: 'spending', fund: true, archived: false, fund_state: { available } })

function show(p: Overview['plan'], f = dec, ui?: React.ReactNode) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ lines: [
    fund(15, 'Travel', 1050), fund(7, 'Transport', 160.49), fund(11, 'Gifts', -93.03), fund(6, 'Food', 0),
    { id: 8, name: 'Kids', kind: 'spending', fund: false, archived: false },
  ] }), { status: 200 })))
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter>{ui ?? <SalaryWaterfall p={p} f={f} ym="2026-12" />}</MemoryRouter>
    </QueryClientProvider>)
}
const row = (label: string) => screen.getByText(label).closest('div, button')!

describe('From this salary', () => {
  it('reads salary − bills − paid yourself − spent = not used yet, split into funds and free to spend', () => {
    show(pulse())
    expect(row('Salary')).toHaveTextContent('Salaryreceived€6,050')
    expect(row('Bills & obligations')).toHaveTextContent('Loan payments 16 Dec, Alimony 17 Dec still to pay€2,362')
    expect(row('Paid yourself first')).toHaveTextContent('done€1,200')
    expect(row('Spent')).toHaveTextContent('€1,027 day-to-day · €489.28 on fund lines€1,517')
    expect(row('Not used yet')).toHaveTextContent('€971.59')
    expect(row('Kept in funds')).toHaveTextContent('€733.75')
    expect(row('Free to spend')).toHaveTextContent('≈ €13.99/day · 17 days left€237.84')
    expect(row('Free to spend')).toHaveClass('text-good')
  })

  it('says how much of what the lines show is not free, and why', () => {
    show(pulse())
    expect(screen.getByTestId('salary-coverage')).toHaveTextContent(
      'Your spending lines show €739.78 left, but only €237.84 of it is free to spend: the plan is €408.91 more than your salary (Travel €650, Kristina present €440), and Gifts went €93.03 over.')
  })

  it('names spending no line counts when the reasons fall short', () => {
    show(pulse({ lines_left: 900, unlined: 160.22 }))
    expect(screen.getByTestId('salary-coverage')).toHaveTextContent(
      'the plan is €408.91 more than your salary (Travel €650, Kristina present €440), Gifts went €93.03 over, and €160.22 went on spending no line counts.')
  })

  it('does not blame a yearly line\'s year-left on spending outside the lines', () => {
    // Insurance €600 a year with €250 paid: its line shows €350 left, €300 more than this month's share.
    show(pulse({ lines_left: 1039.78, unlined: 0 }))
    const note = screen.getByTestId('salary-coverage')
    expect(note).toHaveTextContent('Your spending lines show €1,040 left, but only €237.84 of it is free to spend: the plan is €408.91 more than your salary (Travel €650, Kristina present €440), and Gifts went €93.03 over.')
    expect(note).not.toHaveTextContent('no line counts')
  })

  it('leaves the note out when the lines show no more than is free', () => {
    // A plan with slack and an overdrawn fund: more is free than the lines show.
    show(pulse({ safe_to_spend: 888.34, over_income: undefined, lines_left: 500 }), { ...dec, left_to_spend: 888.34, in_funds: 83.25 })
    expect(screen.queryByTestId('salary-coverage')).toBeNull()
  })

  it('opens the funds held today, carry-over included', async () => {
    show(pulse())
    fireEvent.click(screen.getByRole('button', { name: /Kept in funds/ }))
    const list = await screen.findByTestId('funds-held')
    expect(list).toHaveTextContent('Travel€1,050')
    expect(list).toHaveTextContent('Transport€160.49')
    expect(list).toHaveTextContent('Gifts€93.03 over')
    expect(list).not.toHaveTextContent('Food')
    expect(list).toHaveTextContent('€1,210 held in funds today: €733.75 from this salary, €476.74 saved in earlier months.')
  })

  it('shows money a fund saved earlier as adding to the month, and still opens the balances', async () => {
    show(pulse({ over_income: undefined, fund_overdrawn: 0 }), { ...dec, in_funds: -100, left_to_spend: 1071.59 })
    const btn = screen.getByRole('button', { name: /From funds saved earlier/ })
    expect(btn).toHaveTextContent('+€100')
    expect(row('Free to spend')).toHaveTextContent('€1,072')
    fireEvent.click(btn)
    // No "from this salary" split when the month took from earlier savings.
    expect(await screen.findByTestId('funds-held')).toHaveTextContent('€1,210 held in funds today.')
  })

  it('has no funds row when there are no funds', () => {
    show(pulse({ free: { in_funds: 0 } as Overview['plan']['free'] }), { ...dec, in_funds: 0, left_to_spend: 971.59 })
    expect(screen.queryByRole('button', { name: /funds/ })).toBeNull()
  })

  it('says how much of the spending is not reviewed yet', () => {
    show(pulse(), { ...dec, unreviewed: 42.5 })
    expect(row('Spent')).toHaveTextContent('incl. €42.50 not reviewed yet')
  })

  it('marks an over month and what is still to pay', () => {
    show(pulse({ saved_actual: 200, fixed: [{ name: 'Alimony', budgeted: 1000, spent: 1000 }], over_income: undefined, fund_overdrawn: 0 }),
      { ...dec, spent: 2700, in_funds: 0, left_to_spend: -211.66 })
    expect(row('Bills & obligations')).toHaveTextContent('all paid')
    expect(row('Paid yourself first')).toHaveTextContent('€1,000 still to move')
    expect(row('Over')).toHaveTextContent('€211.66')
    expect(row('Over')).toHaveClass('text-bad')
  })

  it("heads Home's month card with the salary not used yet, split into funds and free to spend", () => {
    const p = pulse({ free_money: dec })
    show(p, dec, <LeftToSpend p={p} ym="2026-12" month="December" />)
    expect(screen.getByText('From your December salary')).toBeInTheDocument()
    expect(screen.getAllByLabelText('€971.59')[0]).toBeInTheDocument()
    expect(screen.getByText('not used yet')).toBeInTheDocument()
    expect(screen.getByText('kept in funds ·', { exact: false }).closest('div')).toHaveTextContent('€733.75 kept in funds · €237.84 free to spend')
  })

  it('falls back to left to spend when the plan has no free-money figures', () => {
    const p = pulse()
    show(p, dec, <LeftToSpend p={p} ym="2026-12" month="December" />)
    expect(screen.getByText('Left to spend this month')).toBeInTheDocument()
    expect(screen.queryByTestId('salary-waterfall')).toBeNull()
  })
})
