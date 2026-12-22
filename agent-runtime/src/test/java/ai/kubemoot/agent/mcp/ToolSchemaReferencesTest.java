package ai.kubemoot.agent.mcp;

import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ToolSchemaReferencesTest {

    private static final ObjectMapper JSON = new ObjectMapper();
    private static final String ROOT = """
            {'$defs':{'text':{'type':'string'},'a/b':{'type':'integer'},'c~d':{'type':'number'},'e f+g':{'type':'null'},
             'first':{'properties':{'next':{'$ref':'#/$defs/second'}}},
             'second':{'properties':{'back':{'$ref':'#/$defs/first'}}}}}""";

    private static JsonNode json(String text) throws JsonProcessingException {
        return JSON.readTree(text.replace('\'', '"'));
    }

    private static JsonNode resolve(String schema) throws JsonProcessingException {
        return new ToolSchemaReferences(json(ROOT)).resolve(json(schema));
    }

    @ParameterizedTest
    @CsvSource(delimiter = '|', quoteCharacter = '`', value = {
        // pointers
        "{'$ref':'#/$defs/a~1b'}      | {'type':'integer'}",
        "{'$ref':'#/$defs/c~0d'}      | {'type':'number'}",
        "{'$ref':'#/$defs/e%20f+g'}   | {'type':'null'}",
        "{'$ref':'#/$defs/100%'}      | {}",
        "{'$ref':'#named'}            | {}",
        "{'$ref':'#/$defs/first'}     | {'properties':{'next':{'properties':{'back':{}}}}}",
        "{'$ref':'https://x/y'}       | {'$ref':'https://x/y'}",
        // a property may be named like a keyword
        "{'properties':{'default':{'$ref':'#/$defs/text'},'$ref':{'type':'string'},'required':{'type':'string'}}} "
            + "| {'properties':{'default':{'type':'string'},'$ref':{'type':'string'},'required':{'type':'string'}}}",
        "{'patternProperties':{'enum':{'$ref':'#/$defs/text'}}} | {'patternProperties':{'enum':{'type':'string'}}}",
        // data is left alone
        "{'enum':[{'$ref':'#/$defs/text'}]}     | {'enum':[{'$ref':'#/$defs/text'}]}",
        "{'const':{'$ref':'#/$defs/text'}}      | {'const':{'$ref':'#/$defs/text'}}",
        "{'example':{'required':true}}          | {'example':{'required':true}}",
        "{'x-ui':{'required':true}}             | {'x-ui':{'required':true}}",
        // shapes a typed reader refuses
        "{'properties':{'a':true},'anyOf':[true]} | {'properties':{'a':{}},'anyOf':[{}]}",
        "{'type':'string','required':true,'properties':[],'anyOf':{},'enum':'a','description':['b']} | {'type':'string'}",
        // schemas elsewhere
        "{'items':{'$ref':'#/$defs/text'},'additionalProperties':false} | {'items':{'type':'string'},'additionalProperties':false}",
        "{'type':['string','null'],'allOf':[{'$ref':'#/$defs/text'}]}   | {'type':['string','null'],'allOf':[{'type':'string'}]}"})
    void aSchemaStandsAlone(String declared, String expected) throws JsonProcessingException {
        assertEquals(json(expected), resolve(declared));
    }

    @Test
    void definitionsThatMultiplyAreCutOff() throws JsonProcessingException {
        var root = JSON.createObjectNode();
        var definitions = root.putObject("$defs");
        for (int i = 0; i < 40; i++) {
            var properties = definitions.putObject("d" + i).putObject("properties");
            properties.putObject("left").put("$ref", "#/$defs/d" + (i + 1));
            properties.putObject("right").put("$ref", "#/$defs/d" + (i + 1));
        }

        var resolved = new ToolSchemaReferences(root).resolve(json("{'$ref':'#/$defs/d0'}"));

        assertTrue(resolved.findValues("left").size() <= ToolSchemaReferences.MAX_REFERENCES);
        assertTrue(resolved.toString().length() < 5_000, "size " + resolved.toString().length());
    }
}
