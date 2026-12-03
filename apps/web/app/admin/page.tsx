"use client";

import {useCallback,useEffect,useRef,useState} from "react";

type Profile={id:string;identity_id:string;display_name:string;profession_code:string;profile_complete:boolean;review_state:string;evidence:{id:string;kind:string;topic_id:string;reference:string;state:string}[]};

export default function AdminPage(){
 const [profiles,setProfiles]=useState<Profile[]>([]);
 const [status,setStatus]=useState("Загрузка…");
 const [code,setCode]=useState("");
 const [busy,setBusy]=useState(false);
 const [notice,setNotice]=useState("");
 const locked=useRef(false);
 const load=useCallback(async(signal?:AbortSignal)=>{
  try{
   const response=await fetch("/v1/admin/specialists/pending",{credentials:"include",cache:"no-store",signal});
   if(!response.ok)throw new Error(response.status===401?"Войдите в систему.":response.status===403?"Нет полномочий модератора.":"Очередь недоступна.");
   const data=await response.json() as {profiles:Profile[]};
   if(!signal?.aborted){setProfiles(data.profiles);setStatus("");}
  }catch(error){if(!signal?.aborted){setProfiles([]);setStatus(error instanceof Error?error.message:"Ошибка загрузки.");}}
 },[]);
 useEffect(()=>{const controller=new AbortController();void load(controller.signal);return ()=>controller.abort();},[load]);
 async function decide(kind:string,id:string,approved:boolean){
  if(locked.current||!/^\d{6}$/.test(code))return;
  if(!window.confirm(approved?"Подтвердить одобрение?":"Подтвердить отклонение?"))return;
  locked.current=true;setBusy(true);setNotice("");
  try{
   const response=await fetch(`/v1/admin/specialists/${kind}/${encodeURIComponent(id)}/decision`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({approved,code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":"Не удалось применить решение.");
   setNotice("Решение сохранено.");await load();
  }catch(error){setNotice(error instanceof Error?error.message:"Ошибка решения.");}
  finally{setCode("");setBusy(false);locked.current=false;}
 }
 const disabled=busy||!/^\d{6}$/.test(code);
 return <main className="panel"><h1>Администрирование APGIC</h1><h2>Очередь модерации специалистов</h2>
 {status?<p role="status">{status}</p>:<><button disabled={busy} onClick={()=>void load()}>Обновить</button>
 <label>Одноразовый код модератора <input value={code} onChange={e=>setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy}/></label>
 {notice&&<p role="status">{notice}</p>}
 {profiles.length===0?<p>Нет заявок на проверку.</p>:profiles.map(p=><article key={p.id}><h3>{p.display_name}</h3><p>{p.profession_code} · {p.review_state}</p>
 {["PENDING","MANUAL_REVIEW"].includes(p.review_state)&&<><button disabled={disabled||!p.profile_complete} onClick={()=>void decide("profile",p.identity_id,true)}>Одобрить профиль</button><button disabled={disabled} onClick={()=>void decide("profile",p.identity_id,false)}>Отклонить профиль</button></>}
 <ul>{p.evidence.map(e=><li key={e.id}>{e.kind} · {e.topic_id} · {e.state} · {e.reference}{e.state==="SUBMITTED"&&<><button disabled={disabled} onClick={()=>void decide("evidence",e.id,true)}>Одобрить документ</button><button disabled={disabled} onClick={()=>void decide("evidence",e.id,false)}>Отклонить документ</button></>}</li>)}</ul></article>)}</>}
 </main>;
}
