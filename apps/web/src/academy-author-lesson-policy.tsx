"use client";
import {useEffect,useRef,useState} from "react";
import {confirmAuthorLessonPolicy,policyValues,readAuthorLessonPolicy,type AuthorLessonPolicy,type PolicyChange,type PolicyRequest,type PolicyScope} from "../../../packages/contracts/src/academy-author-lesson-policy";

const local=(value:string|null)=>{if(!value)return "";const d=new Date(value);return new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,d.getSeconds()||d.getMilliseconds()?19:16);};
const utc=(value:string)=>value?new Date(value).toISOString():null;
const status=(error:unknown)=>(error as {status?:number})?.status;

export default function AcademyAuthorLessonPolicyEditor({scope,enabled,onSessionLost,onNotice}:{scope:PolicyScope;enabled:boolean;onSessionLost:()=>void;onNotice:(text:string)=>void}){
 const [saved,setSaved]=useState<AuthorLessonPolicy|null>(null),[pending,setPending]=useState<PolicyChange|null>(null);
 const [release,setRelease]=useState(""),[deadline,setDeadline]=useState(""),[attempts,setAttempts]=useState(""),[submission,setSubmission]=useState("");
 const [busy,setBusy]=useState(false),[message,setMessage]=useState("");const [pendingKind,setPendingKind]=useState<"schedule"|"assessment">("schedule");
 const epoch=useRef(0),working=useRef(false);
 const callbacks=useRef({onSessionLost,onNotice});callbacks.current={onSessionLost,onNotice};
 const request:PolicyRequest=async(path,body,owner,signal)=>{const response=await fetch(path,{method:body?"POST":"GET",headers:{"X-Academy-Identity":owner,"Content-Type":"application/json"},credentials:"same-origin",cache:"no-store",redirect:"error",signal,body:body?JSON.stringify(body):undefined});if(!response.ok)throw Object.assign(Error("Сервер не подтвердил правила урока."),{status:response.status});return response.json();};
 const apply=(value:AuthorLessonPolicy)=>{setSaved(value);setRelease(local(value.release_at));setDeadline(local(value.deadline_at));setAttempts(value.max_attempts===null?"":String(value.max_attempts));setSubmission(local(value.submission_deadline));};
 const reject=(error:unknown)=>{setSaved(null);setPending(null);setRelease("");setDeadline("");setAttempts("");setSubmission("");setMessage("Правила урока недоступны; редактирование заблокировано.");if(status(error)===401||status(error)===403)callbacks.current.onSessionLost();};
 useEffect(()=>{
  let alive=true;const generation=++epoch.current;working.current=false;setSaved(null);setPending(null);setRelease("");setDeadline("");setAttempts("");setSubmission("");setMessage("");
  if(!enabled)return;
  const controller=new AbortController();const timer=setTimeout(()=>controller.abort(),10000);setBusy(true);
  void readAuthorLessonPolicy(scope,request,controller.signal).then(p=>{if(alive&&epoch.current===generation)apply(p);}).catch(e=>{if(alive&&epoch.current===generation)reject(e);}).finally(()=>{clearTimeout(timer);if(alive&&epoch.current===generation)setBusy(false);});
  return()=>{alive=false;clearTimeout(timer);controller.abort();epoch.current++;};
 },[enabled,scope.owner,scope.course,scope.version,scope.lesson,scope.kind]);
 async function refresh(){
  if(working.current||!enabled)return;working.current=true;const generation=epoch.current;
  const current=()=>generation===epoch.current;
  setBusy(true);setMessage("");
  try{const p=await readAuthorLessonPolicy(scope,request,AbortSignal.timeout(10000));if(current()){apply(p);setPending(null);}}
  catch(e){if(current())reject(e);}
  finally{if(current()){working.current=false;setBusy(false);}}
 }
 async function save(kind:"schedule"|"assessment",readOnly=false){
  if(working.current||!enabled||!saved||saved.state!=="DRAFT")return;
  let change=pending;
  try{
   if(!change){if(readOnly)return;
    const values=policyValues(saved);
    if(kind==="schedule"){values.release_at=utc(release);values.deadline_at=utc(deadline);if(values.release_at&&values.deadline_at&&Date.parse(values.deadline_at)<=Date.parse(values.release_at))throw Error("Окончание должно быть позже открытия урока.");}
    else{values.max_attempts=Number(attempts);values.submission_deadline=utc(submission);if(!Number.isInteger(values.max_attempts)||values.max_attempts<1||values.max_attempts>100)throw Error("Укажите от 1 до 100 попыток.");}
    change={expected_revision:saved.revision,...values};
   }
  }catch(e){setMessage(e instanceof Error?e.message:"Проверьте даты.");return;}
  if(pending&&!readOnly)return;
  working.current=true;const generation=epoch.current,current=()=>generation===epoch.current;
  setBusy(true);setPending(change);if(!readOnly)setPendingKind(kind);setMessage("");
  try{
   const result=await confirmAuthorLessonPolicy(scope,change,request,current,readOnly);if(!result||!current())return;
   apply(result.policy);setPending(null);
   if(result.confirmed){const text=kind==="schedule"?"Расписание урока сохранено.":"Ограничения экзамена сохранены.";setMessage("");callbacks.current.onNotice(text);}
   else setMessage("Сервер содержит другие правила. Проверьте актуальные значения перед повторным сохранением.");
  }catch(e){
   if(!current())return;
   const code=status(e);
   if(code===401||code===403||code===404){reject(e);return;}
   if(code===409||code===400||code===422){
    try{const p=await readAuthorLessonPolicy(scope,request,AbortSignal.timeout(10000));if(current()){apply(p);setPending(null);setMessage("Правила изменились или не приняты. Проверьте актуальные значения и введите изменения заново.");}}
    catch(readError){if(current())reject(readError);}return;
   }
   setMessage("Сохранение пока не подтверждено. Проверьте сохранённые правила, не отправляя повторную запись.");
  }finally{if(current()){working.current=false;setBusy(false);}}
 }
 const editable=!!saved&&saved.state==="DRAFT"&&!busy&&!pending;
 return <div>
  {message&&<p role="status">{message}</p>}
  {saved&&<p>Текущие правила: {saved.state==="DRAFT"?"Черновик":"Опубликованная неизменяемая версия"}</p>}
  <form onSubmit={e=>{e.preventDefault();void save("schedule");}}>
   <label>Открыть урок <input name="release" type="datetime-local" step={1} value={release} disabled={!editable} onChange={e=>setRelease(e.target.value)}/></label>
   <label>Закрыть урок (необязательно) <input name="deadline" type="datetime-local" step={1} value={deadline} disabled={!editable} onChange={e=>setDeadline(e.target.value)}/></label>
   <button disabled={!editable}>Сохранить расписание</button>
  </form>
  {scope.kind==="ASSESSMENT"&&<form onSubmit={e=>{e.preventDefault();void save("assessment");}}>
   <label>Максимум попыток <input name="max_attempts" type="number" min={1} max={100} value={attempts} disabled={!editable} onChange={e=>setAttempts(e.target.value)} required/></label>
   <label>Последний срок сдачи <input name="deadline" type="datetime-local" step={1} value={submission} disabled={!editable} onChange={e=>setSubmission(e.target.value)}/></label>
   <button disabled={!editable}>Сохранить правила экзамена</button>
  </form>}
  {pending&&<button type="button" disabled={busy} onClick={()=>void save(pendingKind,true)}>Проверить сохранённые правила</button>}
  {!pending&&<button type="button" disabled={busy||!enabled} onClick={()=>void refresh()}>Обновить правила урока</button>}
 </div>;
}
