import { DynamicFilter, Priority, TreeNodeDto } from '@shared/types';

export class SearchProjectDto {
  query: string;
  priority?: Priority;
  filters?: DynamicFilter<Record<string, unknown>>;
  tree?: TreeNodeDto;
  rawPayload?: Record<string, any>;
}
