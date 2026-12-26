/// <reference types="vite/client" />

declare module "virtual:dev-accounts" {
  export interface DevAccount {
    label: string;
    email: string;
    password: string;
  }
  const devAccounts: DevAccount[];
  export default devAccounts;
}
