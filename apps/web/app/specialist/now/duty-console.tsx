"use client";
import {useEffect,useRef,useState} from "react";
import {createInstantOperationScope,instantSessionLost,loadInstantSpecialistView,updateInstantPresence,instantPresenceMessage,answerInstantDispatch,type InstantSpecialistView} from "../../../../../packages/contracts/src/instant-journey";
export function DutyConsole(){
 const [view,setView]=useState<InstantSpecialistView|null>(null),[selected,setSelected]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState(""),[message,setMessage]=useState("");
 const scope=useRef(createInstantOperationScope()).current,owner=useRef(""),noticeVersion=useRef<number|null>(null);
 const config=()=>({baseURL:window.location.origin});
 const presence=view?.presence,offers=view?.offers??[],inbox=view?.inbox??[];
 function apply(value:InstantSpecialistView){if(owner.current&&owner.current!==value.presence.specialist_identity_id){scope.invalidate();owner.current="";setView(null);setSelected("");setBusy(false);setMessage("");noticeVersion.current=null;setError("Аккаунт изменился.");return;}
  if(noticeVersion.current!==null&&noticeVersion.current!==value.presence.version){noticeVersion.current=null;setMessage("");}
  owner.current=value.presence.specialist_identity_id;setView(value);setError("");setSelected(old=>value.offers.some(o=>o.id===old&&o.state==="ACTIVE")?old:value.offers.find(o=>o.id===value.presence.offer_id&&o.state==="ACTIVE")?.id??value.offers.find(o=>o.state==="ACTIVE")?.id??"");}
 function unavailable(e:unknown){noticeVersion.current=null;setView(null);setSelected("");setMessage("");if(instantSessionLost(e)){scope.invalidate();owner.current="";setBusy(false);}setError(e instanceof Error?e.message:"Дежурство не подтверждено.");}
 async function refresh(){const current=scope.read();if(!current)return;try{const v=await loadInstantSpecialistView(config(),current);if(current())apply(v);}catch(e){if(current())unavailable(e);}finally{scope.finishRead(current);}}
 useEffect(()=>{scope.invalidate();void refresh();const timer=window.setInterval(()=>{if(document.visibilityState==="visible")void refresh();},3000);return()=>{scope.invalidate();window.clearInterval(timer);};},[scope]);
 async function run(op:(current:()=>boolean)=>Promise<void>){const current=scope.write();if(!current||!view){if(current)scope.finish(current);return;}setBusy(true);setMessage("");noticeVersion.current=null;setError("");try{await op(current);}catch(e){if(current())unavailable(e);}finally{if(current()){scope.finish(current);setBusy(false);}}}
 function toggle(available:boolean){void run(async current=>{if(!view)return;const v=await updateInstantPresence(selected,available,view.presence,config(),current);if(current()){apply(v.view);if(current()){noticeVersion.current=v.view.presence.version;setMessage(instantPresenceMessage(v));}}});}
 function answer(id:string,accept:boolean){void run(async current=>{const v=await answerInstantDispatch(id,accept,owner.current,config(),current);if(current()){apply(v);if(current())setMessage(accept?"Предложение принято. Запись и оплата проверяются отдельно.":"Предложение отклонено.");}});}
 return <div style={{maxWidth:690}}>
  <section style={{padding:20,border:"1px solid #bbb",borderRadius:12,marginTop:18}}>
   <h2>Моя доступность</h2>
   <p aria-live="polite">Текущий статус: <strong>{presence?.state||"Не загружен"}</strong>{presence?.available_until?" · до "+new Date(presence.available_until).toLocaleTimeString("ru-RU"):""}</p>
   <label htmlFor="duty-offer">Предложение для дежурства</label>
   <select id="duty-offer" value={selected} onChange={e=>setSelected(e.target.value)} style={{display:"block",padding:10,marginTop:8,width:"100%"}}>
    {offers.filter(o=>o.state==="ACTIVE").map(o=><option key={o.id} value={o.id}>{o.topic_id} · {(o.price_minor/100).toLocaleString("ru-RU")} {o.currency}</option>)}
   </select>
   {!offers.some(o=>o.state==="ACTIVE")&&<p>Сначала создайте проверенный профиль, опубликуйте продукт и добавьте платное предложение в профессиональном кабинете.</p>}
   <div style={{display:"flex",flexWrap:"wrap",gap:12,marginTop:16}}>
    <button type="button" disabled={busy||!selected||!view} onClick={()=>toggle(true)}>🟢 Принимать сейчас</button>
    <button type="button" disabled={busy||!view} onClick={()=>toggle(false)}>Выйти из дежурства</button>
   </div>
  </section>
  <section style={{padding:20,border:"1px solid #bbb",borderRadius:12,marginTop:18}}>
   <h2>Ожидающие предложения</h2>
   <p>У предложения есть короткий срок ответа. Истёкшие предложения исчезают автоматически.</p>
   {inbox.length===0&&<p>Ожидающих предложений нет.</p>}
   {inbox.map(d=><article key={d.id} style={{padding:"12px 0",borderTop:"1px solid #ccc"}}>
    <strong>Тема: {d.topic_id}</strong> · {d.state}
    {d.price_minor&&<p>Цена: {(d.price_minor/100).toLocaleString("ru-RU")} {d.currency}</p>}
    {d.expires_at&&<p>Срок: {new Date(d.expires_at).toLocaleTimeString("ru-RU")}</p>}
    {d.state==="OFFERED"&&<div style={{display:"flex",gap:12}}><button disabled={busy} onClick={()=>answer(d.id,true)}>Принять</button><button disabled={busy} onClick={()=>answer(d.id,false)}>Отклонить</button></div>}
    {d.state==="ACCEPTED"&&<p>Принято. Для начала требуется подтверждение оплаты; комната недоступна.</p>}
   </article>)}
  </section>
  {message&&<p role="status">{message}</p>}{error&&<p role="alert" style={{color:"#ba2525"}}>{error}</p>}
 </div>;
}
