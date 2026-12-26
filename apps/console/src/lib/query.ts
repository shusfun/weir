import { useSyncExternalStore } from "react";
import { QueryClient, useQuery as useRawQuery, type Query } from "@tanstack/react-query";
import { ApiError, isTransient } from "../api";
export { liveRefetch, useLiveRefetch } from "./live";

export const transientGrace = 120_000;
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => !(error instanceof ApiError && (error.status === 401 || error.extra?.retryable === false)) && count < 1,
      refetchOnWindowFocus: false,
      refetchIntervalInBackground: false,
      staleTime: 15000,
    },
  },
});
type Failure = {since:number;error:unknown;query:Query;timer:ReturnType<typeof setTimeout>};
const failures=new Map<string,Failure>();
const listeners=new Set<()=>void>();
let revision=0;
function emit(){revision++;for(const fn of listeners)fn();}
function subscribe(fn:()=>void){listeners.add(fn);return ()=>{listeners.delete(fn);};}
function snapshot(){return revision;}

// 401 由全局登录态失效处理，不进入左下角后台失败队列以免并发请求堆叠报错。
export function shouldRecordQueryFailure(error: unknown): boolean {
  return !(error instanceof ApiError && error.status === 401);
}

// 显式关闭 retry 或 refetchInterval 的查询不覆盖为暂态 5 秒轮询。
export function shouldPollTransient(options: { retry?: unknown; refetchInterval?: unknown }): boolean {
  return options.retry !== false && options.refetchInterval !== false;
}

export function resetQueryFailures() {
  for (const failure of failures.values()) clearTimeout(failure.timer);
  failures.clear();
  emit();
}

queryClient.getQueryCache().subscribe(event=>{
  const q=event.query, hash=q.queryHash;
  if(event.type==="observerAdded" || event.type==="observerRemoved") { emit(); return; }
  if(event.type==="removed" || event.type==="updated" && event.action.type==="success") {
    const previous=failures.get(hash);
    if(previous){clearTimeout(previous.timer);failures.delete(hash);emit();}
  } else if(event.type==="updated" && (event.action.type==="error" || event.action.type==="failed")) {
    const error=q.state.error??q.state.fetchFailureReason;
    if(!shouldRecordQueryFailure(error)){
      const previous=failures.get(hash);
      if(previous){clearTimeout(previous.timer);failures.delete(hash);emit();}
      return;
    }
    const previous=failures.get(hash);
    if(previous){previous.error=error;emit();}
    else {const since=Date.now();failures.set(hash,{since,error,query:q,timer:setTimeout(emit,transientGrace)});emit();}
  }
});
export function useQueryFailures(){
  useSyncExternalStore(subscribe,snapshot,snapshot);
  return [...failures.values()].filter(f=>f.query.getObserversCount()>0);
}
function visibleError(error:unknown,since:number){return !isTransient(error)||Date.now()-since>=transientGrace;}

// Failed refetches retain the data and its mounted content. The shared notice
// reports background failures without replacing the page or its form.
export const useQuery: typeof useRawQuery = ((options:any, client?:QueryClient)=>{
  const interval=options.refetchInterval;
  const pollTransient=shouldPollTransient(options);
  const result=useRawQuery({refetchIntervalInBackground:false,...options,refetchInterval:(q:Query)=>pollTransient&&isTransient(q.state.error)?5000:typeof interval==="function"?interval(q):interval},client);
  useSyncExternalStore(subscribe,snapshot,snapshot);
  const q=(client??queryClient).getQueryCache().find({queryKey:options.queryKey,exact:true});
  const failure=q?failures.get(q.queryHash):undefined;
  const error=result.error??failure?.error;
  if(!error)return result;
  if(!shouldRecordQueryFailure(error))
    return {...result,error,isError:true,isLoadingError:result.data===undefined,isRefetchError:result.data!==undefined,isPending:false,isLoading:false,status:"error"};
  if(result.data!==undefined || (pollTransient && !visibleError(error,failure?.since??Date.now())))
    return {...result,error:null,isError:false,isLoadingError:false,isRefetchError:false,isPending:result.data===undefined,isLoading:result.data===undefined,status:result.data===undefined?"pending":"success"};
  return {...result,error,isError:true,isLoadingError:true,isRefetchError:false,isPending:false,isLoading:false,status:"error"};
}) as typeof useRawQuery;

export function visibleBackgroundFailures(failures:ReturnType<typeof useQueryFailures>) {
  return failures.filter(f=>f.query.state.data!==undefined&&visibleError(f.error,f.since));
}
