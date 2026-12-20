"use client";

import {useEffect,useState} from "react";

type Day={day:string;captured_minor:string;refunded_minor:string;instructed_fee_minor:string};
type Currency={currency:string;captured_minor:string;refunded_minor:string;net_capture_minor:string;instructed_fee_minor:string;captures:number;refunds:number;pending_payments:number;ambiguous_payments:number;pending_payment_minor:string;pending_refunds:number;ambiguous_refunds:number;pending_refund_minor:string;series:Day[]};
type Report={no_show_financial_review?:{booking_id:string;order_id:string;responsibility:string;basis:string;amount_minor:string;currency:string;revision:number;refund_eligible:boolean;refund_state:string|null}[];observed_at:string;days:number;timezone:string;currencies:Currency[];reconciliation:{runs:number;matched_results:number;mismatch_results:number;needs_recheck?:number;open_discrepancies:number}};

function money(raw:string,currency:string){
 const n=BigInt(raw);
 const negative=n<0n;
 const abs=negative?-n:n;
 const digits=new Intl.NumberFormat("ru-RU",{style:"currency",currency}).resolvedOptions().maximumFractionDigits??2;
 const scale=10n**BigInt(digits);
 return (negative?"−":"")+(abs/scale).toLocaleString("ru-RU")+(digits?","+String(abs%scale).padStart(digits,"0"):"")+" "+currency;
}
function chartWidth(value:string,max:bigint){return max===0n?0:Number(BigInt(value)*10000n/max)/100;}
export function FinancePanel(){
 const [days,setDays]=useState(30);
 const [revision,setRevision]=useState(0);
 const [data,setData]=useState<Report|null>(null);
 const [error,setError]=useState("");
 const [currency,setCurrency]=useState("");
 useEffect(()=>{
  const controller=new AbortController();
  setData(null);setError("");
  async function load(){
   try{
    const r=await fetch("/v1/admin/finance?days="+days,{credentials:"include",cache:"no-store",signal:controller.signal});
    if(!r.ok)throw new Error(r.status===401||r.status===403?"Нет полномочий.":"Финансовая сводка недоступна.");
    const result=await r.json() as Report;
    if(!controller.signal.aborted){setData(result);setCurrency(previous=>result.currencies.some(c=>c.currency===previous)?previous:result.currencies[0]?.currency??"");}
   }catch(e){if(!controller.signal.aborted)setError(e instanceof Error?e.message:"Не удалось загрузить данные.");}
  }
  void load();return()=>controller.abort();
 },[days,revision]);
 const selected=data?.currencies.find(c=>c.currency===currency);
 const max=selected?.series.reduce((m,d)=>[BigInt(d.captured_minor),BigInt(d.refunded_minor)].reduce((a,b)=>a>b?a:b,m),0n)??0n;
 return <section aria-label="Финансовая аналитика"><h2>Финансовая аналитика</h2>
 <label>Период <select value={days} onChange={e=>setDays(Number(e.target.value))}><option value={7}>7 дней</option><option value={30}>30 дней</option><option value={90}>90 дней</option></select></label>
 <button onClick={()=>setRevision(n=>n+1)}>Обновить финансы</button>
 {error&&<p role="alert">{error}</p>}{!data&&!error&&<p role="status">Загрузка финансовой сводки…</p>}
 {data&&<><p>Данные на {new Date(data.observed_at).toLocaleString("ru-RU")}. Группировка по UTC. Суммы в минорных единицах каждой валюты отдельно; конвертации нет.</p>
 <dl className="admin-finance-cards"><div><dt>Запуски сверки</dt><dd>{data.reconciliation.runs}</dd></div><div><dt>Совпадения сверки</dt><dd>{data.reconciliation.matched_results}</dd></div><div><dt>Расхождения за период</dt><dd>{data.reconciliation.mismatch_results}</dd></div><div><dt>Выплаты на перепроверку</dt><dd>{data.reconciliation.needs_recheck??"—"}</dd></div><div><dt>Открытые расхождения сейчас</dt><dd>{data.reconciliation.open_discrepancies}</dd></div></dl>
 <section><h3>Неявки: финансовая проверка</h3><p>Основания для рассмотрения возврата, не разрешения на списание.</p>{data.no_show_financial_review?.length?<table><thead><tr><th>Заказ</th><th>Ответственность</th><th>Основание</th><th>Сумма заказа</th><th>Возврат</th></tr></thead><tbody>{data.no_show_financial_review.map(i=><tr key={i.order_id}><td>{i.order_id}</td><td>{i.responsibility}</td><td>{i.basis}</td><td>{money(i.amount_minor,i.currency)}</td><td>{i.refund_state??(i.refund_eligible?<NoShowRefundApproval key={i.revision} booking={i.booking_id} revision={i.revision} onDone={()=>setRevision(n=>n+1)}/>:"Возврат недоступен")}</td></tr>)}</tbody></table>:<p>Нет доступных случаев.</p>}</section>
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
