import { Body, Controller, Get, Post, Query } from '@nestjs/common';
import { Priority } from '@shared/types';

@Controller('tasks')
export class TasksController {
  @Get()
  listTasks(@Query('priority') priority?: Priority) {
    return { priority };
  }

  @Post()
  createTask(@Body() body: { title: string; done?: boolean }) {
    return body;
  }
}
