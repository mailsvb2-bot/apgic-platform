"use client";

import {useEffect,useState} from "react";
import {formatFinanceMinor as money} from "../../../../packages/contracts/src/finance-money";

type Day={day:string;captured_minor:string;refunded_minor:string;instructed_fee_minor:string};
type Currency={currency:string;captured_minor:string;refunded_minor:string;net_capture_minor:string;instructed_fee_minor:string;captures:number;refunds:number;pending_payments:number;ambiguous_payments:number;pending_payment_minor:string;pending_refunds:number;ambiguous_refunds:number;pending_refund_minor:string;series:Day[]};
type NoShowPage={total_cases:number;page_size:number;after:string;next_cursor:string};
type Report={no_show_financial_review_page?:NoShowPage;no_show_financial_review?:{booking_id:string;order_id:string;responsibility:string;basis:string;amount_minor:string;currency:string;revision:number;refund_eligible:boolean;refund_state:string|null}[];observed_at:string;days:number;timezone:string;currencies:Currency[];reconciliation:{runs:number;matched_results:number;mismatch_results:number;needs_recheck?:number;open_discrepancies:number}};

function checkNoShowPage(report:Report,after:string){
 const page=report.no_show_financial_review_page;
 if(!page){if(after)throw new Error("История неявок недоступна на этой странице.");return;}
 const rows=report.no_show_financial_review;
 if(!Array.isArray(rows)||page.after!==after||page.page_size!==100||!Number.isSafeInteger(page.total_cases)||page.total_cases<rows.length||
    rows.length>100||typeof page.next_cursor!=="string"||
    (page.next_cursor!==""&&(rows.length!==100||page.next_cursor!==rows[rows.length-1]?.order_id||page.next_cursor===after))){
  throw new Error("Не удалось подтвердить страницу истории неявок.");
 }
}

function chartWidth(value:string,max:bigint){return max===0n?0:Number(BigInt(value)*10000n/max)/100;}
export function FinancePanel(){
 const [days,setDays]=useState(30);
 const [revision,setRevision]=useState(0);
 const [data,setData]=useState<Report|null>(null);
 const [error,setError]=useState("");
 const [currency,setCurrency]=useState("");
 const [history,setHistory]=useState<string[]>([""]);
 const after=history[history.length-1];
 useEffect(()=>{
  const controller=new AbortController();
  setData(null);setError("");
  async function load(){
   try{
    const r=await fetch("/v1/admin/finance?days="+days+(after?"&no_show_after="+encodeURIComponent(after):""),{credentials:"include",cache:"no-store",signal:controller.signal});
    if(!r.ok)throw new Error(r.status===401||r.status===403?"Нет полномочий.":r.status===409?"История неявок изменилась. Вернитесь к началу списка.":"Финансовая сводка недоступна.");
    const result=await r.json() as Report;
    checkNoShowPage(result,after);
    if(!controller.signal.aborted){setData(result);setCurrency(previous=>result.currencies.some(c=>c.currency===previous)?previous:result.currencies[0]?.currency??"");}
   }catch(e){if(!controller.signal.aborted)setError(e instanceof Error?e.message:"Не удалось загрузить данные.");}
  }
  void load();return()=>controller.abort();
 },[days,revision,after]);
 const selected=data?.currencies.find(c=>c.currency===currency);
 const max=selected?.series.reduce((m,d)=>[BigInt(d.captured_minor),BigInt(d.refunded_minor)].reduce((a,b)=>a>b?a:b,m),0n)??0n;
 return <section aria-label="Финансовая аналитика"><h2>Финансовая аналитика</h2>
 <label>Период <select value={days} onChange={e=>{setHistory([""]);setDays(Number(e.target.value));}}><option value={7}>7 дней</option><option value={30}>30 дней</option><option value={90}>90 дней</option></select></label>
 <button onClick={()=>setRevision(n=>n+1)}>Обновить финансы</button>
 {error&&<><p role="alert">{error}</p>{after&&<button type="button" onClick={()=>setHistory([""])}>К началу списка неявок</button>}</>}{!data&&!error&&<p role="status">Загрузка финансовой сводки…</p>}
 {data&&<><p>Данные на {new Date(data.observed_at).toLocaleString("ru-RU")}. Группировка по UTC. Суммы в минорных единицах каждой валюты отдельно; конвертации нет.</p>
 <dl className="admin-finance-cards"><div><dt>Запуски сверки</dt><dd>{data.reconciliation.runs}</dd></div><div><dt>Актуальные совпадения за период</dt><dd>{data.reconciliation.matched_results}</dd></div><div><dt>Актуальные расхождения за период</dt><dd>{data.reconciliation.mismatch_results}</dd></div><div><dt>Выплаты на перепроверку</dt><dd>{data.reconciliation.needs_recheck??"—"}</dd></div><div><dt>Открытые расхождения сейчас</dt><dd>{data.reconciliation.open_discrepancies}</dd></div></dl>
 <section><h3>Неявки: финансовая проверка</h3><p>Основания для рассмотрения возврата, не разрешения на списание. История неявок за всё время, независимо от периода финансовой сводки.</p>
 {data.no_show_financial_review_page?<p>Заказов в доступной истории: {data.no_show_financial_review_page.total_cases}. Страница {history.length}; показано {data.no_show_financial_review?.length??0}.</p>:<p>Показано не более 100 случаев; полный счётчик и продолжение не предоставлены.</p>}{data.no_show_financial_review?.length?<table><thead><tr><th>Заказ</th><th>Ответственность</th><th>Основание</th><th>Сумма заказа</th><th>Возврат</th></tr></thead><tbody>{data.no_show_financial_review.map(i=><tr key={i.order_id}><td>{i.order_id}</td><td>{i.responsibility}</td><td>{i.basis}</td><td>{money(i.amount_minor,i.currency)}</td><td>{i.refund_state??(i.refund_eligible?<NoShowRefundApproval key={i.revision} booking={i.booking_id} revision={i.revision} onDone={()=>setRevision(n=>n+1)}/>:"Возврат недоступен")}</td></tr>)}</tbody></table>:<p>{after?"На этой странице нет доступных случаев.":"Нет доступных случаев."}</p>}
 {data.no_show_financial_review_page&&<div aria-label="Страницы истории неявок">
 <button type="button" disabled={history.length===1} onClick={()=>{setData(null);setHistory(h=>h.slice(0,-1));}}>Предыдущая страница неявок</button>
 <button type="button" disabled={!data.no_show_financial_review_page.next_cursor} onClick={()=>{const next=data.no_show_financial_review_page?.next_cursor;if(next){setData(null);setHistory(h=>[...h,next]);}}}>Следующая страница неявок</button>
 </div>}</section>
 {!selected?<p>Нет подтверждённых финансовых событий за период и незавершённых операций.</p>:<>
 <label>Валюта <select value={currency} onChange={e=>setCurrency(e.target.value)}>{data.currencies.map(c=><option key={c.currency}>{c.currency}</option>)}</select></label>
 <dl className="admin-finance-cards">{[["Подтверждённые списания",money(selected.captured_minor,currency)],["Подтверждённые возвраты",money(selected.refunded_minor,currency)],["Списания минус возвраты",money(selected.net_capture_minor,currency)],["Комиссия по инструкциям",money(selected.instructed_fee_minor,currency)],["Число списаний",selected.captures],["Число возвратов",selected.refunds],["Ожидающие платежи сейчас",selected.pending_payments],["Неопределённые платежи",selected.ambiguous_payments],["Ожидающие возвраты сейчас",selected.pending_refunds],["Неопределённые возвраты",selected.ambiguous_refunds],["Сумма ожидающих платежей",money(selected.pending_payment_minor,currency)],["Сумма ожидающих возвратов",money(selected.pending_refund_minor,currency)]].map(([label,value])=><div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
 <p>Списания минус возвраты — не прибыль платформы. Комиссии по инструкциям не означают получение денег. Споры и выплаты отражаются отдельно в финансовом контуре.</p>
 <h3>Динамика списаний и возвратов</h3><div className="admin-finance-legend"><span>Списания</span><span>Возвраты</span></div>
 <div className="admin-finance-chart">{selected.series.map(d=><div key={d.day} className="admin-finance-day"><time>{d.day}</time><div><div className="admin-finance-track"><span style={{width:chartWidth(d.captured_minor,max)+"%"}}/></div><div className="admin-finance-track refund"><span style={{width:chartWidth(d.refunded_minor,max)+"%"}}/></div></div><div>{money(d.captured_minor,currency)}<br/>{money(d.refunded_minor,currency)}</div></div>)}</div>
 </>}</>}
 </section>;
}

function NoShowRefundApproval({booking,revision,onDone}:{booking:string;revision:number;onDone:()=>void}){
 const [reason,setReason]=useState(""),[code,setCode]=useState(""),[confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const valid=confirmed&&reason.trim().length>=10&&/^\d{6}$/.test(code);
 async function submit(){
  if(!valid||busy)return;
  setBusy(true);setError("");
  try{
   const r=await fetch("/v1/admin/bookings/"+encodeURIComponent(booking)+"/no-show-refund",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({reason:reason.trim(),code,expected_revision:revision})});
   if(!r.ok)throw new Error("Возврат не разрешён. Проверьте актуальность решения, платёж и полномочия.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Возврат не разрешён.");}
  finally{setCode("");setBusy(false);}
 }
 return <details><summary>Разрешить полный возврат</summary><label>Основание <input value={reason} maxLength={500} disabled={busy} onChange={e=>{setReason(e.target.value);setConfirmed(false);}}/></label><label><input type="checkbox" checked={confirmed} disabled={busy} onChange={e=>setConfirmed(e.target.checked)}/> Подтверждаю полный возврат исходного платежа</label><label>Код <input value={code} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy} onChange={e=>setCode(e.target.value)}/></label><button disabled={!valid||busy} onClick={()=>void submit()}>Разрешить</button>{error&&<p role="alert">{error}</p>}</details>;
}
