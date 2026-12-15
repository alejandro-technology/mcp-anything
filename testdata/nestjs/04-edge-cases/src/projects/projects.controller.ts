import { Body, Controller, Get, Param, Post } from '@nestjs/common';
import { SearchProjectDto } from '@dto/search-project.dto';

// @Get('fake-line-comment')
/* @Post('fake-block-comment') @Delete(':fakeId') */

@Controller('projects')
export class ProjectsController {
  @Get()
  listProjects() {
    const hint = "@Put('fake-string-route')";
    const id = 1;
    const tpl = `@Patch('fake-template-${id}')`;
    return { hint, tpl };
  }

  @Post('search')
  searchProjects(@Body() body: SearchProjectDto) {
    return body;
  }

  @Get(':id')
  getProject(@Param('id') id: string) {
    return { id };
  }
}
