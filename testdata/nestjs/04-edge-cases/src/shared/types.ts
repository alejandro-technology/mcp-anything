export type Priority = 'low' | 'medium' | 'high';

export type DynamicFilter<T> = { [K in keyof T]?: T[K] };

export class TreeNodeDto {
  label: string;
  children?: TreeNodeDto[];
}
