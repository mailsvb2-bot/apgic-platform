"use client";

import {useCallback,useEffect,useRef,useState} from "react";
import {usePathname} from "next/navigation";

type Account={authenticated:boolean;legacy_session:boolean;email:string;registration_available:boolean;privileged:boolean};
type State={account:Account|null;legacy:boolean;admin:boolean;ready:boolean;registrationAvailable:boolean};
const empty:State={account:null,legacy:false,admin:false,ready:false,registrationAvailable:false};

export default function PersonalNavLink({inline=false}:{inline?:boolean}={}){
 const pathname=usePathname();
 const [state,setState]=useState<State>(empty);
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const [open,setOpen]=useState(false);
 const generation=useRef(0);
 const menu=useRef<HTMLDetailsElement>(null);
 const refresh=useCallback(async()=>{
  const id=++generation.current;
  const get=async(path:string)=>fetch(path,{credentials:"same-origin",cache:"no-store",headers:{Accept:"application/json"}});
  try{
   const response=await get("/v1/account/email/status");
   const account:Account|null=response.ok?await response.json():null;
   const authenticated=account?.authenticated===true&&typeof account.email==="string"&&account.email.length>0;
   // Legacy personal workspaces remain discoverable, but are not email logins.
   const legacy=!authenticated&&(await get("/v1/client/personal")).status===200;
   const admin=authenticated&&account?.privileged===true&&await get("/v1/admin/overview").then(r=>r.status===200).catch(()=>false);
   if(id!==generation.current)return;
   setState({account:authenticated?account:null,legacy,admin,ready:true,registrationAvailable:account?.registration_available===true});
   const url=new URL(window.location.href);
   if(url.searchParams.get("signed_in")==="1"){
    url.searchParams.delete("signed_in");
    window.history.replaceState(window.history.state,"",url.pathname+url.search+url.hash);
    if(authenticated)setNotice("Вы успешно вошли в APGIC");
   }
  }catch{if(id===generation.current)setState({...empty,ready:true});}
 },[]);
 useEffect(()=>{
  void refresh();
  const update=()=>void refresh();
  const visible=()=>{if(document.visibilityState==="visible")update()};
  window.addEventListener("focus",update);
  window.addEventListener("pageshow",update);
  window.addEventListener("apgic:client-session-established",update);
  document.addEventListener("visibilitychange",visible);
  const timer=window.setInterval(update,60000);
  return()=>{generation.current++;window.clearInterval(timer);window.removeEventListener("focus",update);window.removeEventListener("pageshow",update);window.removeEventListener("apgic:client-session-established",update);document.removeEventListener("visibilitychange",visible);};
 },[refresh,pathname]);
 useEffect(()=>{setOpen(false);if(menu.current)menu.current.open=false;},[pathname]);
 useEffect(()=>{if(!notice)return;const timer=window.setTimeout(()=>setNotice(""),6000);return()=>window.clearTimeout(timer)},[notice]);
 useEffect(()=>{
  if(!open)return;
  const outside=(e:PointerEvent)=>{if(!menu.current?.contains(e.target as Node)){if(menu.current)menu.current.open=false;setOpen(false)}};
  const escape=(e:KeyboardEvent)=>{if(e.key==="Escape"){if(menu.current)menu.current.open=false;setOpen(false);menu.current?.querySelector("summary")?.focus()}};
  document.addEventListener("pointerdown",outside);document.addEventListener("keydown",escape);
  return()=>{document.removeEventListener("pointerdown",outside);document.removeEventListener("keydown",escape)};
 },[open]);
 async function logout(){
  if(busy)return;setBusy(true);
  try{
   const r=await fetch("/v1/account/email/logout",{method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},body:"{}"});
   if(!r.ok)throw Error();
   generation.current++;setState({...empty,ready:true});window.location.replace("/");
  }catch{setNotice("Не удалось выйти. Повторите попытку.");setBusy(false)}
 }
 if(pathname==="/admin"||(!inline&&pathname==="/"))return null;
 const returnTo=pathname==="/account"?"/":pathname;
 if(!state.ready||(!state.account&&!state.legacy&&!state.registrationAvailable))return null;
 const content=<>
  {state.account?<details ref={menu} className="apgic-profile-menu" onToggle={e=>setOpen(e.currentTarget.open)}>
   <summary><span className="apgic-profile-avatar" aria-hidden="true">{state.account.email[0].toUpperCase()}</span><span>Мой профиль</span><span className="apgic-session-dot" aria-label="Вы вошли в аккаунт"/></summary>
   <div className="apgic-profile-panel"><strong className="apgic-profile-email">{state.account.email}</strong><small>Вы вошли в аккаунт</small>
    <a href="/personal">Личный кабинет</a><a href="/personal#personal-upcoming">Мои записи</a><a href="/academy">Обучение</a><a href="/account">Настройки аккаунта</a>
    {state.admin&&<a href="/admin">Управление платформой</a>}
    <button type="button" disabled={busy} onClick={()=>void logout()}>Выйти</button>
   </div>
  </details>:<>{state.legacy&&<a href="/personal">Мой кабинет</a>}{state.registrationAvailable&&<a href={"/account?return_to="+encodeURIComponent(returnTo)}>Вход и регистрация</a>}</>}
  {notice&&<div className="apgic-session-notice" role="status">{notice}</div>}
 </>;
 return inline?content:<div className="apgic-session-bar" aria-label="Учётная запись APGIC">{content}</div>;
}
