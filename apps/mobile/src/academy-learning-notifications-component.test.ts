import {test} from "node:test";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import ts from "typescript";
import * as contract from "../../../packages/contracts/src/academy-learning-notices.ts";
import * as nativeTransport from "./native-academy-notices.ts";

type Element={type:string,props:Record<string,unknown>,children:unknown[]};
const flatten=(value:unknown):Element[]=>{
 if(!value||typeof value!=="object"||!("children" in value))return [];
 const node=value as Element;return [node,...node.children.flatMap(flatten)];
};
const label=(value:unknown):string=>value&&typeof value==="object"&&"children" in value?(value as Element).children.map(label).join(""):String(value??"");
const owner="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",time="2027-01-01T10:00:00Z";
const original={enabled:true,learning_updates:true,assessment_results:false,certificate_updates:false};
const source=readFileSync(new URL("./native-academy-learning-notifications.tsx",import.meta.url),"utf8");
const compiled=ts.transpileModule(source,{compilerOptions:{module:ts.ModuleKind.CommonJS,jsx:ts.JsxEmit.React,esModuleInterop:true,target:ts.ScriptTarget.ES2022}}).outputText;

test("native Academy preferences keep confirmed receipt on history 503, but clear on revoked or changed authority",async()=>{
 for(const mode of ["503","403","switch","consent"]){
  let cursor=0,first=true,posts=0,readback=0,history=0,failedHistory=false,stored={...original};
  const states:unknown[]=[],effects:(()=>void)[]=[];
  const React={
   createElement:(type:string,props:Record<string,unknown>|null,...children:unknown[]):Element=>({type,props:props??{},children:children.flat(Infinity)}),
   useState(initial:unknown){const i=cursor++;if(!(i in states))states[i]=initial;return [states[i],(value:unknown)=>{states[i]=typeof value==="function"?value(states[i]):value;}];},
   useRef(initial:unknown){const i=cursor++;if(!(i in states))states[i]={current:initial};return states[i];},
   useEffect(effect:()=>void){cursor++;if(first)effects.push(effect);}
  };
  const RN={AppState:{currentState:"active",addEventListener:()=>({remove(){}})},Pressable:"Pressable",Text:"Text",View:"View"};
  const fetchFixture:typeof fetch=async(input,init)=>{
   const pathname=new URL(String(input)).pathname;
   if(pathname==="/v1/client/personal"){
    return Response.json({identity_id:failedHistory&&mode==="switch"?other:owner,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
   }
   assert.equal(new Headers(init?.headers).get("X-Academy-Notification-Identity"),owner);
   if(pathname==="/v1/academy/me/notifications"){
    if(init?.method==="POST"){posts++;stored=JSON.parse(String(init.body));return Response.json(stored);}
    if(posts)readback++;
    return Response.json(failedHistory&&mode==="consent"?{...stored,assessment_results:false}:stored);
   }
   assert.equal(pathname,"/v1/academy/me/learning-notices");history++;
   if(posts&&history===2){failedHistory=true;return new Response(null,{status:mode==="403"?403:503});}
   return Response.json({identity_id:owner,observed_at:time,enabled:true,items:[]});
  };
  const exports:Record<string,unknown>={};
  const requireModule=(id:string)=>id==="react"?React:id==="react-native"?RN:id==="../../../packages/contracts/src/academy-learning-notices.ts"?contract:id==="./native-academy-notices.ts"?nativeTransport:assert.fail("Unexpected module "+id);
  runInNewContext(compiled,{exports,require:requireModule,React,fetch:fetchFixture,URL,Headers,AbortController,setTimeout,clearTimeout});
  const component=exports.default as (props:{baseURL:string;sessionCookie:string})=>Element;
  const render=()=>{cursor=0;const result=component({baseURL:"https://fixture.invalid",sessionCookie:"fixture"});if(first){first=false;for(const effect of effects)effect();}return result;};
  const press=(tree:Element,text:string)=>{const button=flatten(tree).find(n=>n.type==="Pressable"&&label(n).includes(text));assert.ok(button,text);(button.props.onPress as ()=>void)();};
  const settle=async()=>{for(let i=0;i<20;i++)await new Promise<void>(resolve=>setImmediate(resolve));};
  render();let view=render();press(view,"Настроить уведомления");await settle();view=render();
  press(view,"Проверить уведомления об обучении");await settle();view=render();
  assert.match(label(view),/В выбранных категориях уведомлений пока нет/);
  press(view,"Результаты проверки");view=render();press(view,"Сохранить согласия");await settle();view=render();
  assert.equal(posts,1);assert.ok(readback>=1);assert.equal(history,2);assert.equal(stored.assessment_results,true);
  if(mode==="503"){
   assert.match(label(view),/Настройки уведомлений сохранены/);assert.match(label(view),/История уведомлений временно недоступна/);
   assert.doesNotMatch(label(view),/Не удалось подтвердить уведомления текущего аккаунта|В выбранных категориях уведомлений пока нет/);
   const checkbox=flatten(view).find(n=>n.props.accessibilityRole==="checkbox"&&label(n).includes("Результаты проверки"));
   assert.equal((checkbox?.props.accessibilityState as {checked:boolean}).checked,true);
   press(view,"Проверить уведомления об обучении");await settle();view=render();assert.match(label(view),/В выбранных категориях уведомлений пока нет/);assert.equal(posts,1);
  }else{
   assert.match(label(view),/Не удалось подтвердить уведомления текущего аккаунта/);
   assert.doesNotMatch(label(view),/Настройки уведомлений сохранены|Сохранить согласия|История уведомлений временно недоступна/);
  }
 }
});
