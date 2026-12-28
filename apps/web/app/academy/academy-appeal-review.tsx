"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {academyAppealDecision,academyAppealDefinitiveRejection,watchAcademyAppealQueue,type AcademyAppealDecision,type AcademyAppealReviewWork} from "../../../../packages/contracts/src/academy-access.ts";
import {readConfirmedAcademyAppealQueue,submitConfirmedAcademyAppeal,readConfirmedAcademyAppealReceipt,type ConfirmedAppealCommand,type ConfirmedAppealRequest} from "../../../../packages/contracts/src/academy-appeal-confirmed.ts";

async function request<T>(path:string,signal:AbortSignal,body?:unknown,owner?:string):Promise<T>{
 const response=await fetch(path,{method:body===undefined?"GET":"POST",credentials:"same-origin",cache:"no-store",
  headers:{"Content-Type":"application/json","Accept":"application/json",...(owner?{"X-Academy-Identity":owner}:{})},redirect:"error",signal,body:body===undefined?undefined:JSON.stringify(body)});
 if(!response.ok)throw Object.assign(new Error("Проверка полномочий или решения не подтверждена."),{status:response.status});
 return response.json();
}
export default function AcademyAppealReview(){
 const [open,setOpen]=useState(false),[items,setItems]=useState<AcademyAppealReviewWork[]>([]);
 const [cursor,setCursor]=useState<string|undefined>(undefined),[nextCursor,setNextCursor]=useState<string|undefined>(undefined);
 const [draft,setDraft]=useState<string|null>(null),[evidence,setEvidence]=useState("");
 const [pending,setPending]=useState<ConfirmedAppealCommand|null>(null),[busy,setBusy]=useState(false),[notice,setNotice]=useState("");
 const generation=useRef(0),running=useRef(false),owner=useRef<string|undefined>(undefined);
 const close=useCallback(()=>{
  generation.current++;running.current=false;owner.current=undefined;setCursor(undefined);setNextCursor(undefined);setOpen(false);setItems([]);setDraft(null);setEvidence("");setPending(null);setBusy(false);
 },[]);
 useEffect(()=>{
  const hide=()=>{if(document.visibilityState!=="visible"){close();setNotice("");}};
  const changed=()=>{close();setNotice("");};
  document.addEventListener("visibilitychange",hide);window.addEventListener("apgic:client-session-established",changed);
  return ()=>{document.removeEventListener("visibilitychange",hide);window.removeEventListener("apgic:client-session-established",changed);generation.current++;};
 },[close]);
 useEffect(()=>{
  if(!open||busy||pending)return;
  const epoch=generation.current;
  return watchAcademyAppealQueue(async signal=>{
   const value=await readConfirmedAcademyAppealQueue((path,body,expected)=>request(path,signal,body,expected),owner.current,cursor);
   if(epoch!==generation.current||signal.aborted)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
   owner.current=value.identity;setNextCursor(value.nextCursor);return {appeals:value.appeals};
  },
   ()=>epoch===generation.current&&document.visibilityState==="visible",
   list=>{setItems(list);if(draft&&!list.some(item=>item.id===draft&&item.state==="UNDER_REVIEW")){setDraft(null);setEvidence("");}},
   (error)=>{close();setNotice((error as {status?:number})?.status===409?"Очередь изменилась. Откройте её заново с первой страницы.":"Очередь апелляций не подтверждена. Нужны действующие полномочия независимого проверяющего.");});
 },[open,busy,pending,draft,cursor,close]);
 const navigate=(after?:string)=>{
  if(busy||pending||running.current||!owner.current||after===cursor)return;
  generation.current++;setItems([]);setNextCursor(undefined);setDraft(null);setEvidence("");setCursor(after);
 };
 const submit=async(work?:AcademyAppealReviewWork,decision?:AcademyAppealDecision["input"]["decision"])=>{
  if(running.current||!open||document.visibilityState!=="visible")return;
  let exact:ConfirmedAppealCommand;
  const recovery=pending!==null;
  try {
   if(!owner.current)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
   exact=pending??{owner:owner.current,decision:academyAppealDecision(work!,decision!,decision==="UNDER_REVIEW"?"":evidence)};
   if(exact.owner!==owner.current)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
  }catch{setNotice("Проверьте полномочия, решение и основание.");return;}
  running.current=true;const epoch=++generation.current;
  setPending(exact);setBusy(true);setCursor(undefined);setNextCursor(undefined);setItems([]);setDraft(null);setEvidence("");
  try{
   const send:ConfirmedAppealRequest=(path,body,expected)=>request(path,AbortSignal.timeout(15000),body,expected);
   if(recovery)await readConfirmedAcademyAppealReceipt(send,exact);
   else await submitConfirmedAcademyAppeal(send,exact);
   if(epoch!==generation.current)return;
   setPending(null);setNotice(exact.decision.input.decision==="UNDER_REVIEW"?"Апелляция принята на независимый пересмотр.":"Решение по апелляции подтверждено. Исходная оценка сохранена.");
  }catch(error){
   if(epoch!==generation.current)return;
   if(academyAppealDefinitiveRejection(error)){close();setNotice("Решение отклонено сервером. Откройте очередь заново.");}
   else setNotice("Ответ не подтверждён. Проверьте сохранённое решение без повторной отправки.");
  }finally{if(epoch===generation.current){running.current=false;setBusy(false);}}
 };
 return <section aria-label="Независимый пересмотр" className="panel">
  <h2>Апелляции на оценку</h2><p>Независимый пересмотр не меняет первоначальную оценку. Доступ только по утверждённому полномочию.</p>
  {!open?<button onClick={()=>{generation.current++;setNotice("");setOpen(true);}}>Открыть независимый пересмотр</button>:
   <button onClick={()=>{close();setNotice("");}}>Закрыть пересмотр</button>}
  {notice&&<p role="status">{notice}</p>}
  {open&&pending?<button disabled={busy} onClick={()=>void submit()}>Проверить то же решение по апелляции</button>:open&&items.map(item=><article key={item.id}>
   <h3>{item.course_title} — {item.lesson_title}</h3>
   <p>Исходная оценка: {item.original_score}/100 · {item.original_result} · {item.rubric_version}</p>
   {item.state==="SUBMITTED"?<button disabled={busy} onClick={()=>void submit(item,"UNDER_REVIEW")}>Принять апелляцию</button>:<>
    <p>Причина: {item.reason}</p><p style={{whiteSpace:"pre-wrap"}}>{item.response_text}</p>
    <p>Основание первоначальной оценки: {item.original_evidence_ref||"не указано"}</p>
    {draft!==item.id?<button onClick={()=>{setDraft(item.id);setEvidence("");}}>Рассмотреть эту апелляцию</button>:<>
     <label>Основание независимого решения <input value={evidence} maxLength={2000} onChange={event=>setEvidence(event.target.value)}/></label>
     <button disabled={busy||!evidence.trim()} onClick={()=>void submit(item,"UPHELD")}>Удовлетворить апелляцию</button>
     <button disabled={busy||!evidence.trim()} onClick={()=>void submit(item,"REJECTED")}>Отклонить апелляцию</button>
    </>}
   </>}
  </article>)}
  {open&&!pending&&!busy&&cursor&&<button onClick={()=>navigate()}>К началу очереди</button>}
  {open&&!pending&&!busy&&nextCursor&&<button onClick={()=>navigate(nextCursor)}>Следующая страница апелляций</button>}
  {open&&!pending&&!items.length&&<p>Ожидание подтверждённой очереди или нет доступных апелляций.</p>}
 </section>;
}
