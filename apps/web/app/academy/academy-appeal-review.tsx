"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {academyAppealQueuePath,academyAppealDecision,academyAppealDecisionPath,academyAppealReceiptMatches,academyAppealDefinitiveRejection,watchAcademyAppealQueue,type AcademyAppealDecision,type AcademyAppealReviewWork} from "../../../../packages/contracts/src/academy-access.ts";

async function request<T>(path:string,signal:AbortSignal,body?:unknown):Promise<T>{
 const response=await fetch(path,{method:body===undefined?"GET":"POST",credentials:"same-origin",cache:"no-store",
  headers:{"Content-Type":"application/json","Accept":"application/json"},signal,body:body===undefined?undefined:JSON.stringify(body)});
 if(!response.ok)throw Object.assign(new Error("Проверка полномочий или решения не подтверждена."),{status:response.status});
 return response.json();
}
export default function AcademyAppealReview(){
 const [open,setOpen]=useState(false),[items,setItems]=useState<AcademyAppealReviewWork[]>([]);
 const [draft,setDraft]=useState<string|null>(null),[evidence,setEvidence]=useState("");
 const [pending,setPending]=useState<AcademyAppealDecision|null>(null),[busy,setBusy]=useState(false),[notice,setNotice]=useState("");
 const generation=useRef(0),running=useRef(false);
 const close=useCallback(()=>{
  generation.current++;running.current=false;setOpen(false);setItems([]);setDraft(null);setEvidence("");setPending(null);setBusy(false);
 },[]);
 useEffect(()=>{
  const hide=()=>{if(document.visibilityState!=="visible"){close();setNotice("");}};
  document.addEventListener("visibilitychange",hide);
  return ()=>{document.removeEventListener("visibilitychange",hide);generation.current++;};
 },[close]);
 useEffect(()=>{
  if(!open||busy||pending)return;
  const epoch=generation.current;
  return watchAcademyAppealQueue(signal=>request(academyAppealQueuePath,signal),
   ()=>epoch===generation.current&&document.visibilityState==="visible",
   list=>{setItems(list);if(draft&&!list.some(item=>item.id===draft&&item.state==="UNDER_REVIEW")){setDraft(null);setEvidence("");}},
   ()=>{close();setNotice("Очередь апелляций не подтверждена. Нужны действующие полномочия независимого проверяющего.");});
 },[open,busy,pending,draft,close]);
 const submit=async(work?:AcademyAppealReviewWork,decision?:AcademyAppealDecision["input"]["decision"])=>{
  if(running.current||!open||document.visibilityState!=="visible")return;
  let exact:AcademyAppealDecision;
  try {exact=pending??academyAppealDecision(work!,decision!,decision==="UNDER_REVIEW"?"":evidence);}
  catch{setNotice("Выберите решение и укажите основание.");return;}
  running.current=true;const epoch=++generation.current;
  setPending(exact);setBusy(true);setItems([]);setDraft(null);setEvidence("");
  try{
   const receipt=await request(academyAppealDecisionPath(exact),AbortSignal.timeout(15000),exact.input);
   if(epoch!==generation.current)return;
   if(!academyAppealReceiptMatches(exact,receipt))throw new Error("ACADEMY_UNCONFIRMED_APPEAL_RECEIPT");
   setPending(null);setNotice(exact.input.decision==="UNDER_REVIEW"?"Апелляция принята на независимый пересмотр.":"Решение по апелляции подтверждено. Исходная оценка сохранена.");
  }catch(error){
   if(epoch!==generation.current)return;
   if(academyAppealDefinitiveRejection(error)){close();setNotice("Решение отклонено сервером. Откройте очередь заново.");}
   else setNotice("Ответ не подтверждён. Повторите проверку того же решения.");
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
  {open&&!pending&&!items.length&&<p>Ожидание подтверждённой очереди или нет доступных апелляций.</p>}
 </section>;
}
